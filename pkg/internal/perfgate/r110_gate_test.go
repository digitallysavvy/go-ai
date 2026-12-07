package perfgate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// r110rec records what check reports; a Fatal stops the case as in testing.T.
type r110rec struct {
	errs  []string
	fatal string
}

type r110stop struct{}

func (r *r110rec) Helper()                   {}
func (r *r110rec) Logf(f string, a ...any)   {}
func (r *r110rec) Errorf(f string, a ...any) { r.errs = append(r.errs, fmt.Sprintf(f, a...)) }
func (r *r110rec) Fatalf(f string, a ...any) { r.fatal = fmt.Sprintf(f, a...); panic(r110stop{}) }
func (r *r110rec) Fatal(a ...any)            { r.fatal = fmt.Sprint(a...); panic(r110stop{}) }
func (r *r110rec) failed() bool              { return r.fatal != "" || len(r.errs) > 0 }
func (r *r110rec) text() string              { return r.fatal + strings.Join(r.errs, "\n") }

func r110run(id string, f func(), opts ...Option) (rec *r110rec) {
	rec = &r110rec{}
	defer func() {
		if p := recover(); p != nil {
			if _, ok := p.(r110stop); !ok {
				panic(p)
			}
		}
	}()
	check(rec, id, f, opts...)
	return rec
}

// r110ops allocates n objects of 64 bytes per call.
func r110ops(n int) func() {
	return func() {
		for i := 0; i < n; i++ {
			sink = make([]byte, 64)
		}
	}
}

func r110baseline(t *testing.T, m map[string]Entry) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "perf_baseline.json")
	if m != nil {
		b, _ := json.Marshal(m)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	baselinePathOverride = p
	t.Cleanup(func() { baselinePathOverride = "" })
}

func r110entry(allocs, bytes float64) Entry {
	return Entry{Allocs: allocs, Bytes: bytes, RaceAllocs: allocs, RaceBytes: bytes}
}

// The gate fails, and does not pass vacuously, when it cannot find its
// numbers: no baseline file, an unreadable one, an entry missing for a
// registered case, or an entry without numbers for the mode of the run.
func TestR110GateFailsWithoutBaseline(t *testing.T) {
	s := Measure(r110ops(40))
	good := r110entry(s.Allocs, s.Bytes)

	t.Run("within the baseline passes", func(t *testing.T) {
		r110baseline(t, map[string]Entry{"p/Case": good})
		if rec := r110run("p/Case", r110ops(40)); rec.failed() {
			t.Fatalf("unexpected failure: %s", rec.text())
		}
	})
	t.Run("no baseline file", func(t *testing.T) {
		r110baseline(t, nil)
		rec := r110run("p/Case", r110ops(40))
		if rec.fatal == "" || !strings.Contains(rec.fatal, "cannot be read") {
			t.Fatalf("a missing baseline file must fail: %+v", rec)
		}
	})
	t.Run("unparseable baseline file", func(t *testing.T) {
		r110baseline(t, nil)
		if err := os.WriteFile(baselinePathOverride, []byte("{"), 0o644); err != nil {
			t.Fatal(err)
		}
		if rec := r110run("p/Case", r110ops(40)); rec.fatal == "" {
			t.Fatal("a broken baseline file must fail")
		}
	})
	t.Run("empty baseline: no entry for a registered case", func(t *testing.T) {
		r110baseline(t, map[string]Entry{})
		rec := r110run("p/Case", r110ops(40))
		if !strings.Contains(rec.fatal, "no baseline entry") {
			t.Fatalf("a missing entry must fail with 'no baseline entry': %+v", rec)
		}
	})
	t.Run("entry of another case only", func(t *testing.T) {
		r110baseline(t, map[string]Entry{"p/Other": good})
		if rec := r110run("p/Case", r110ops(40)); !strings.Contains(rec.fatal, "no baseline entry") {
			t.Fatalf("%+v", rec)
		}
	})
	t.Run("entry without numbers for this mode", func(t *testing.T) {
		r110baseline(t, map[string]Entry{"p/Case": {}})
		if rec := r110run("p/Case", r110ops(40)); rec.fatal == "" {
			t.Fatalf("an entry of zeros must fail: %+v", rec)
		}
	})
}

// A path that became 3x more expensive fails, in allocations and in bytes; a
// path that became much cheaper fails as a stale baseline.
func TestR110GateFailsOnThreeTimesTheWork(t *testing.T) {
	s := Measure(r110ops(40))
	r110baseline(t, map[string]Entry{"p/Case": r110entry(s.Allocs, s.Bytes)})
	if rec := r110run("p/Case", r110ops(120)); len(rec.errs) < 2 || !strings.Contains(rec.text(), "allocs per op") || !strings.Contains(rec.text(), "bytes per op") {
		t.Fatalf("3x the allocations must fail in allocs and bytes: %+v", rec)
	}
	if rec := r110run("p/Case", func() {
		for i := 0; i < 40; i++ {
			sink = make([]byte, 64*3)
		}
	}); len(rec.errs) == 0 || !strings.Contains(rec.text(), "bytes per op") {
		t.Fatalf("3x the bytes must fail: %+v", rec)
	}
	if rec := r110run("p/Case", r110ops(10)); len(rec.errs) == 0 || !strings.Contains(rec.text(), "stale") {
		t.Fatalf("a much cheaper path must fail as a stale baseline: %+v", rec)
	}
}

// -perfgate.update may create the file; an ordinary run never does.
func TestR110UpdateMayStartFromNothingCheckMayNot(t *testing.T) {
	r110baseline(t, nil)
	if _, err := loadBaselineForUpdate(); err != nil {
		t.Fatalf("update from a missing file: %v", err)
	}
	if _, err := LoadBaseline(); err == nil {
		t.Fatal("LoadBaseline of a missing file must be an error")
	}
}
