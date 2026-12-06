// Package perfgate is the load-insensitive performance gate of the SDK's
// safety guards (cycle checks, deep copies, merges).
//
// A pull-request run never asserts a wall-clock threshold: the machines are
// shared and noisy. It asserts two things instead:
//
//  1. Check: allocations and bytes per operation of a hot path stay within
//     a small margin of the checked-in baseline (testdata/perf_baseline.json):
//     allocLimit (plain: baseline + max(1, 2%); -race: + max(2, 6%)) and
//     byteLimit (plain: x1.25 + 256; -race: x1.5 + 1024). Both are counted
//     by the runtime, so they do not depend on load. The minimum of several
//     runs is used.
//  2. CheckScaling: the cost at Factor*n over the cost at n stays under a
//     bound. For a linear path the ratio is about 8 (Factor 8) and the bound
//     is 14; a path that went quadratic gives about 64. A path that must not
//     depend on n at all (a []float64 the cycle guard skips) uses Time, which
//     compares the minimum of several timed samples of the SAME process, so a
//     slow machine slows both sides; the bound is far from both the good
//     ratio (about 1) and the bad one (about 8), and a ratio over the bound is
//     measured again before it is reported. A same-process comparison against a
//     reference implementation was tried and dropped: under a load average
//     of 190 it read 2.5x to 4x for code that is 1.0x to 1.3x when idle.
//
// Allocation counts under the race detector differ from the plain build, so
// every baseline entry holds two sets of numbers, one per mode, and a run
// compares against the set of its own mode. Scaling checks run in both modes.
//
// Using it from a package's perf_gate_test.go:
//
//	func TestPerfGate(t *testing.T) {
//		perfgate.Check(t, "internal/cycleguard/HasCycleMessages10k", func() { HasCycle(msgs) })
//	}
//	func TestScaling(t *testing.T) {
//		perfgate.CheckScaling(t, perfgate.Scale{ID: "...", N: 1250, Build: func(n int) func() {...}})
//	}
//
// Refresh the baseline after a deliberate change: run the package tests with
// -perfgate.update (once without and once with -race), then add one line
// "<id>: reason" to PERF_CHANGES.md for each entry that changed. The
// perfgate tests fail on an entry without such a line.
package perfgate

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
)

// DefaultMaxRatio is the bound of the cost at 8n over the cost at n for a
// path that is linear (about 8) and must not be quadratic (about 64).
const DefaultMaxRatio = 14

var spread = flag.Int("perfgate.spread", 0, "measure each Check case this many times and log the run-to-run spread instead of asserting")

var update = flag.Bool("perfgate.update", false, "rewrite the perfgate baseline entries measured by this run (see PERF_CHANGES.md)")

// Entry is one baseline row: operation cost in the plain build and under the
// race detector.
//
// JSONv2, when set, holds the numbers of a build whose encoding/json runs on
// encoding/json/v2 (Go 1.27, or GOEXPERIMENT=jsonv2): the standard encoder
// allocates differently there, and a path that encodes through it costs what
// the encoder costs. Only such a build reads it; a row that costs the same on
// both has none.
type Entry struct {
	Allocs     float64 `json:"allocs"`
	Bytes      float64 `json:"bytes"`
	RaceAllocs float64 `json:"raceAllocs"`
	RaceBytes  float64 `json:"raceBytes"`
	JSONv2     *Entry  `json:"jsonv2,omitempty"`
}

// Sample is the measured cost of one operation.
type Sample struct {
	Allocs, Bytes float64
}

var fileMu sync.Mutex

// baselinePathOverride redirects the baseline file in unit tests.
var baselinePathOverride string

// BaselinePath is the checked-in baseline file.
func BaselinePath() string {
	if baselinePathOverride != "" {
		return baselinePathOverride
	}
	return filepath.Join(packageDir(), "testdata", "perf_baseline.json")
}

// ChangesPath is the log every baseline change must be explained in.
func ChangesPath() string {
	return filepath.Join(packageDir(), "PERF_CHANGES.md")
}

// packageDir is the directory of this package on disk. The source path the
// compiler recorded is used when it exists; under -trimpath it is the import
// path ("github.com/digitallysavvy/go-ai/pkg/internal/perfgate/gate.go"), so
// the directory is found from the module root above the test's working
// directory (go test runs in the package directory).
func packageDir() string {
	_, file, _, _ := runtime.Caller(0)
	dir := filepath.Dir(file)
	if st, err := os.Stat(dir); err == nil && st.IsDir() && filepath.IsAbs(dir) {
		return dir
	}
	if wd, err := os.Getwd(); err == nil {
		for d := wd; ; d = filepath.Dir(d) {
			if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
				return filepath.Join(d, "pkg", "internal", "perfgate")
			}
			if filepath.Dir(d) == d {
				break
			}
		}
	}
	return dir
}

// LoadBaseline reads the baseline file. A file that cannot be read is an
// error, never an empty baseline: a gate that cannot find its numbers must
// fail, not pass vacuously (only -perfgate.update starts from nothing).
func LoadBaseline() (map[string]Entry, error) {
	b, err := os.ReadFile(BaselinePath())
	if err != nil {
		return nil, fmt.Errorf("perfgate: the baseline file %s cannot be read: %w", BaselinePath(), err)
	}
	m := map[string]Entry{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("perfgate: %s: %w", BaselinePath(), err)
	}
	return m, nil
}

// loadBaselineForUpdate is LoadBaseline for -perfgate.update, which may create
// the file.
func loadBaselineForUpdate() (map[string]Entry, error) {
	if _, err := os.Stat(BaselinePath()); os.IsNotExist(err) {
		return map[string]Entry{}, nil
	}
	return LoadBaseline()
}

func saveBaseline(m map[string]Entry) error {
	// json.Marshal sorts map keys, so the file is stable.
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(BaselinePath(), append(b, '\n'), 0o644)
}

// Measure returns the minimum cost of one call of f over several trials. The
// minimum of the counted allocations is stable under load because only the
// calling goroutine's work is the same every time and a trial disturbed by
// other allocations is discarded.
func Measure(f func()) Sample {
	const trials, iters = 3, 1
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)
	f() // warm-up: lazy tables, sync.Once, type caches
	best := Sample{Allocs: -1, Bytes: -1}
	var m0, m1 runtime.MemStats
	for i := 0; i < trials; i++ {
		runtime.ReadMemStats(&m0)
		for j := 0; j < iters; j++ {
			f()
		}
		runtime.ReadMemStats(&m1)
		a := float64(m1.Mallocs-m0.Mallocs) / iters
		b := float64(m1.TotalAlloc-m0.TotalAlloc) / iters
		if best.Allocs < 0 || a < best.Allocs {
			best.Allocs = a
		}
		if best.Bytes < 0 || b < best.Bytes {
			best.Bytes = b
		}
	}
	return best
}

func mode() string {
	if RaceEnabled {
		return "-race"
	}
	return "plain build"
}

func entryFor(e Entry) (allocs, bytes float64) {
	return entryForBuild(e, StdJSONv2)
}

// entryForBuild is entryFor for a build whose encoder is (v2) or is not on
// encoding/json/v2.
func entryForBuild(e Entry, v2 bool) (allocs, bytes float64) {
	if v2 && e.JSONv2 != nil {
		e = *e.JSONv2
	}
	if RaceEnabled {
		return e.RaceAllocs, e.RaceBytes
	}
	return e.Allocs, e.Bytes
}

func setEntry(e *Entry, s Sample) {
	if StdJSONv2 {
		setJSONv2(e, s)
		return
	}
	if RaceEnabled {
		e.RaceAllocs, e.RaceBytes = s.Allocs, s.Bytes
	} else {
		e.Allocs, e.Bytes = s.Allocs, s.Bytes
	}
}

// setJSONv2 records s for a build on encoding/json/v2 without touching the
// numbers of the other builds: a measurement the row's own numbers already
// hold (within the gate's limits) leaves no override, so a path the encoder
// does not change keeps one set of numbers.
func setJSONv2(e *Entry, s Sample) {
	base := *e
	base.JSONv2 = nil
	over := base
	if e.JSONv2 != nil {
		over = *e.JSONv2
	}
	baseA, baseB := entryForBuild(base, false)
	if s.Allocs <= allocLimit(baseA) && !(baseA >= 20 && s.Allocs < baseA*0.7) {
		s.Allocs = baseA
	}
	if s.Bytes <= byteLimit(baseB) && !(baseB >= 20 && s.Bytes < baseB*0.7) {
		s.Bytes = baseB
	}
	if RaceEnabled {
		over.RaceAllocs, over.RaceBytes = s.Allocs, s.Bytes
	} else {
		over.Allocs, over.Bytes = s.Allocs, s.Bytes
	}
	over.JSONv2 = nil
	if over == base {
		e.JSONv2 = nil
		return
	}
	e.JSONv2 = &over
}

// Check runs the operation f and fails when its allocations or bytes per call
// exceed the baseline entry id (allocLimit, byteLimit), or fall under 70% of it
// (the baseline is then stale and hides the next regression). id is
// "<package path under pkg/>/<Case>"; the case name must appear in that
// package's perf_gate_test.go.
func Check(t *testing.T, id string, f func(), opts ...Option) {
	t.Helper()
	check(t, id, f, opts...)
}

// reporter is the part of *testing.T that check uses (a unit test passes a
// recorder to see the failures).
type reporter interface {
	Helper()
	Logf(format string, args ...any)
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
	Fatal(args ...any)
}

func check(t reporter, id string, f func(), opts ...Option) {
	t.Helper()
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if *spread > 0 {
		lo := Measure(f)
		hi := lo
		for i := 1; i < *spread; i++ {
			m := Measure(f)
			lo.Allocs, lo.Bytes = min(lo.Allocs, m.Allocs), min(lo.Bytes, m.Bytes)
			hi.Allocs, hi.Bytes = max(hi.Allocs, m.Allocs), max(hi.Bytes, m.Bytes)
		}
		t.Logf("SPREAD %s %s allocs %.0f..%.0f bytes %.0f..%.0f", id, mode(), lo.Allocs, hi.Allocs, lo.Bytes, hi.Bytes)
		return
	}
	got := Measure(f)
	pkg := id
	if i := lastSlash(id); i >= 0 {
		pkg = id[:i]
	}
	repro := fmt.Sprintf("go test ./pkg/%s -run TestPerfGate -count=1 -v", pkg)
	if *update {
		fileMu.Lock()
		defer fileMu.Unlock()
		base, err := loadBaselineForUpdate()
		if err != nil {
			t.Fatal(err)
		}
		e := base[id]
		setEntry(&e, got)
		base[id] = e
		if err := saveBaseline(base); err != nil {
			t.Fatal(err)
		}
		t.Logf("perfgate: updated %s (%s): %.0f allocs, %.0f bytes per op; add a line %q to pkg/internal/perfgate/PERF_CHANGES.md", id, mode(), got.Allocs, got.Bytes, id+": <reason>")
		return
	}
	base, err := LoadBaseline()
	if err != nil {
		t.Fatal(err)
	}
	e, ok := base[id]
	if !ok {
		t.Fatalf("perfgate %s: no baseline entry. Add it: run `%s -perfgate.update` (and again with -race), then add the line %q to pkg/internal/perfgate/PERF_CHANGES.md. Measured %.0f allocs, %.0f bytes per op.", id, repro, id+": <reason>", got.Allocs, got.Bytes)
	}
	wantA, wantB := entryFor(e)
	limA, limB := allocLimit(wantA), byteLimit(wantB)
	skipBytes := RaceEnabled && o.raceBytesUnstable != ""
	// A count over the limit is measured again before it is reported: a
	// number that does not reproduce (a pooled buffer refilled after a GC
	// cycle) is not a regression. The minimum over all the measurements is
	// what is compared.
	for retry := 0; retry < 2 && (got.Allocs > limA || (!skipBytes && got.Bytes > limB)); retry++ {
		again := Measure(f)
		got.Allocs, got.Bytes = min(got.Allocs, again.Allocs), min(got.Bytes, again.Bytes)
	}
	if wantA == 0 && wantB == 0 && (got.Allocs != 0 || got.Bytes != 0) {
		t.Fatalf("perfgate %s: the baseline has no numbers for the %s. Run `%s -perfgate.update` in that mode. Measured %.0f allocs, %.0f bytes per op.", id, mode(), repro, got.Allocs, got.Bytes)
	}
	if got.Allocs > limA {
		t.Errorf("perfgate %s (%s): %.0f allocs per op, baseline %.0f (limit %.0f). The path got more expensive: find the new work, or, if it is deliberate, refresh with `%s -perfgate.update` and explain it in PERF_CHANGES.md.", id, mode(), got.Allocs, wantA, limA, repro)
	}
	if !skipBytes && got.Bytes > limB {
		t.Errorf("perfgate %s (%s): %.0f bytes per op, baseline %.0f (limit %.0f). The path allocates more memory: find the new work, or, if it is deliberate, refresh with `%s -perfgate.update` and explain it in PERF_CHANGES.md.", id, mode(), got.Bytes, wantB, limB, repro)
	}
	if wantA >= 20 && got.Allocs < wantA*0.7 {
		t.Errorf("perfgate %s (%s): %.0f allocs per op, baseline %.0f: the baseline is stale (a cheaper path hides the next regression). Refresh with `%s -perfgate.update` and explain it in PERF_CHANGES.md.", id, mode(), got.Allocs, wantA, repro)
	}
}

// Option adjusts one Check case.
type Option func(*options)

type options struct{ raceBytesUnstable string }

// RaceBytesUnstable skips the bytes assertion under the race detector for a
// case whose bytes per op vary there between runs (spread measured with
// -perfgate.spread=20); reason says what was measured.
func RaceBytesUnstable(reason string) Option {
	return func(o *options) { o.raceBytesUnstable = reason }
}

// allocLimit is the most allocations per op a case may make. The count of a
// fixed input in one goroutine is deterministic (spread 0 over 20 runs in the
// plain build), so the slack is 1 allocation or 2%. Under the race detector
// the count drifts up to about 6% between runs on the small, lock-heavy cases
// (measured), so the slack is 2 allocations or 6%.
func allocLimit(base float64) float64 {
	if RaceEnabled {
		return base + max(2, base*0.06)
	}
	return base + max(1, base*0.02)
}

// byteLimit is the most bytes per op: plain-build bytes vary by under 0.01%
// (measured), the limit leaves 25% for other Go versions and platforms; under
// the race detector it is 50%.
func byteLimit(base float64) float64 {
	if RaceEnabled {
		return base*1.5 + 1024
	}
	return base*1.25 + 256
}

func lastSlash(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return i
		}
	}
	return -1
}

// Scale describes a scaling check: the cost of Build(N*Factor)() over the cost
// of Build(N)().
type Scale struct {
	ID string
	// N is the small size; the large one is N*Factor (default 8).
	N      int
	Factor int
	// Build returns the operation for size n. Setup belongs in Build, not in
	// the returned function.
	Build func(n int) func()
	// Max is the largest accepted ratio (default DefaultMaxRatio).
	Max float64
	// Time compares timed samples instead of allocations: for a path that
	// must cost the same at every size (Max about 3), where allocation
	// counts say nothing because the defect only walks memory.
	Time bool
}

type ratio struct {
	what string
	v    float64
}

// scalingRatios measures the cost at N*Factor over the cost at N: one ratio
// per metric (allocations and, when it is more than a few KB, bytes; or time).
func scalingRatios(s Scale) []ratio {
	small, large := s.Build(s.N), s.Build(s.N*s.Factor)
	if s.Time {
		return []ratio{{"time", minTime(large) / minTime(small)}}
	}
	a, b := Measure(small), Measure(large)
	out := []ratio{{"allocs", (b.Allocs + 1) / (a.Allocs + 1)}}
	if a.Bytes > 4096 || b.Bytes > 4096 {
		out = append(out, ratio{"bytes", (b.Bytes + 1) / (a.Bytes + 1)})
	}
	return out
}

// CheckScaling fails when the cost grows faster than the bound from size N to
// size N*Factor.
func CheckScaling(t *testing.T, s Scale) {
	t.Helper()
	if s.Factor == 0 {
		s.Factor = 8
	}
	if s.Max == 0 {
		s.Max = DefaultMaxRatio
	}
	rs := scalingRatios(s)
	// A time ratio over the bound is measured again (twice at most) and the
	// smallest value kept: a burst of load during one of the samples is not a
	// regression, a loop that walks 8x the elements is 8x every time.
	for retry := 0; s.Time && retry < 2 && rs[0].v > s.Max; retry++ {
		if again := scalingRatios(s); again[0].v < rs[0].v {
			rs = again
		}
	}
	for _, r := range rs {
		if r.v > s.Max {
			t.Errorf("perfgate scaling %s (%s): the %s at n=%d is %.1fx the %s at n=%d, bound %.1fx (linear is about %d, quadratic about %d). Reproduce: go test ./pkg/%s -run 'TestScaling' -count=1 -v", s.ID, mode(), r.what, s.N*s.Factor, r.v, r.what, s.N, s.Max, s.Factor, s.Factor*s.Factor, packageOf(s.ID))
		}
	}
}

func packageOf(id string) string {
	if i := lastSlash(id); i >= 0 {
		return id[:i]
	}
	return id
}

// minTime is the smallest per-call time of several samples, each long enough
// (about 0.3 ms) to be well above the timer's resolution. Only ratios of two
// such values are ever used.
func minTime(f func()) float64 {
	f()
	iters := 1
	for {
		start := time.Now()
		for i := 0; i < iters; i++ {
			f()
		}
		if time.Since(start) > 300*time.Microsecond || iters >= 1<<20 {
			break
		}
		iters *= 2
	}
	best := -1.0
	for s := 0; s < 9; s++ {
		start := time.Now()
		for i := 0; i < iters; i++ {
			f()
		}
		d := float64(time.Since(start)) / float64(iters)
		if best < 0 || d < best {
			best = d
		}
	}
	if best < 1 {
		best = 1
	}
	return best
}
