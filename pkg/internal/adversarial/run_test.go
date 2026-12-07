package adversarial_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// The entries below model the defect classes of the ledger. They are
// registered under "selftest/..." names so a Matrix over a real package never
// meets them: this package's tests call Run on them directly. Each model
// defect must be caught with the right attribution, and each model fix must
// pass: that is the proof the runner and the kind list FAIL on the defects
// they are for.

// walkAny is an unguarded recursive walker (L01 L26 L49 L50 shape).
func walkAny(v any) int {
	switch x := v.(type) {
	case map[string]any:
		n := 1
		for _, c := range x {
			n += walkAny(c)
		}
		return n
	case []any:
		n := 1
		for _, c := range x {
			n += walkAny(c)
		}
		return n
	}
	return 1
}

// walkGuarded is the same walk with a path guard that reports an error.
var errCycle = errors.New("value contains a reference cycle")

func walkGuarded(v any, path map[uintptr]bool, depth int) (int, error) {
	if depth > 10000 {
		return 0, errors.New("too deep")
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map, reflect.Slice:
		if rv.IsNil() {
			return 1, nil
		}
		id := rv.Pointer()
		if rv.Kind() == reflect.Slice && rv.Len() == 0 {
			return 1, nil
		}
		if path[id] {
			return 0, errCycle
		}
		path[id] = true
		defer delete(path, id)
		n := 1
		for _, c := range elems(rv) {
			k, err := walkGuarded(c, path, depth+1)
			if err != nil {
				return 0, err
			}
			n += k
		}
		return n, nil
	}
	return 1, nil
}

func elems(rv reflect.Value) []any {
	var out []any
	if rv.Kind() == reflect.Map {
		it := rv.MapRange()
		for it.Next() {
			out = append(out, it.Value().Interface())
		}
		return out
	}
	for i := 0; i < rv.Len(); i++ {
		out = append(out, rv.Index(i).Interface())
	}
	return out
}

func init() {
	adversarial.Register(adversarial.Entry{
		Name: "selftest/ok.Marshal", Kinds: []string{"cyclic-map", "cyclic-slice", "ordinary-object", "wide-map-10k", "shared-map-twice"}, OnCycle: adversarial.CycleError, ErrContains: "cycle",
		Call: func(v any) (any, error) { return nil, jsonErr(v) },
	})
	adversarial.Register(adversarial.Entry{
		Name: "selftest/unguarded.Walk", Kinds: []string{"cyclic-map", "cyclic-map-two-branch", "wide-map-10k", "map-int-key", "named-string-map-key"},
		Call: func(v any) (any, error) { return walkAny(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "selftest/guarded.Walk", Kinds: []string{"cyclic-map", "cyclic-map-two-branch", "cyclic-slice", "cyclic-map-mutual", "ordinary-object", "shared-map-twice", "shared-slice-twice", "shared-sub-slice", "typed-nil-map", "typed-nil-slice"},
		OnCycle: adversarial.CycleError, ErrContains: "reference cycle",
		Call: func(v any) (any, error) { return walkGuarded(v, map[uintptr]bool{}, 0) },
	})
	adversarial.Register(adversarial.Entry{
		Name: "selftest/hang.Spin", Kinds: []string{"cyclic-map", "wide-map-10k", "map-int-key"},
		Call: func(v any) (any, error) {
			if m, ok := v.(map[string]any); ok && m["self"] != nil {
				<-make(chan struct{}) // a hang the watchdog must end
			}
			return nil, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		// A CPU spin (an exponential walk): the CPU bound must end it.
		Name: "selftest/cpuspin.Spin", Kinds: []string{"cyclic-map", "wide-map-10k"},
		Call: func(v any) (any, error) {
			if m, ok := v.(map[string]any); ok && m["self"] != nil {
				x := 0
				for {
					x++
					if x < 0 {
						return x, nil
					}
				}
			}
			return nil, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		// Slow on the wall clock, free on the CPU: what a starved runner looks like.
		Name: "selftest/wallslow.Sleep", Kinds: []string{"ordinary-object", "wide-map-10k"},
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			time.Sleep(1500 * time.Millisecond)
			return nil, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		// L60: reflect.Value.Len on a pointer panics.
		Name: "selftest/ptrlen.Panic", Groups: []string{adversarial.GroupPointer},
		Call: func(v any) (any, error) { return reflect.ValueOf(v).Len(), nil },
	})
	adversarial.Register(adversarial.Entry{
		// L16: dereferencing a typed nil.
		Name: "selftest/typednil.Panic", Groups: []string{adversarial.GroupTypedNil},
		Call: func(v any) (any, error) {
			if n, ok := v.(*adversarial.Node); ok {
				return n.Name, nil
			}
			return nil, nil
		},
	})
	adversarial.Register(adversarial.Entry{
		// CycleError entry that swallows the cycle (returns no error).
		Name: "selftest/swallow.Cycle", Groups: []string{adversarial.GroupMap}, OnCycle: adversarial.CycleError,
		Call: func(v any) (any, error) { return nil, nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "selftest/skipped.Walk", Kinds: []string{"cyclic-map", "cyclic-map-two-branch", "cyclic-map-mutual", "wide-map-10k"},
		Skip: map[string]string{
			"cyclic-map": "known defect: T1, see cr-th-A.md", "cyclic-map-two-branch": "known defect: T1",
			"cyclic-map-mutual": "known defect: T1",
		},
		Call: func(v any) (any, error) { return walkAny(v), nil },
	})
}

func jsonErr(v any) error {
	_, err := json.Marshal(v)
	return err
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func quick() adversarial.RunOptions {
	return adversarial.RunOptions{PerKind: 3 * time.Second, WallNet: 3 * time.Second}
}

type memo struct {
	once sync.Once
	rep  *adversarial.Report
	err  error
}

var memos sync.Map // entry name -> *memo: each child run once per test binary

// run returns the report of one entry, running its child processes once even
// when several tests ask (a process start costs up to a second under -race).
func run(t *testing.T, name string) (adversarial.Entry, *adversarial.Report) {
	t.Helper()
	e, ok := adversarial.Lookup(name)
	if !ok {
		t.Fatalf("entry %q not registered", name)
	}
	mi, _ := memos.LoadOrStore(name, &memo{})
	m := mi.(*memo)
	m.once.Do(func() { m.rep, m.err = adversarial.Run(e, quick()) })
	if m.err != nil {
		t.Fatal(m.err)
	}
	return e, m.rep
}

type recorder struct {
	testing.TB
	errs []string
}

func (r *recorder) Helper() {}
func (r *recorder) Errorf(f string, a ...any) {
	r.errs = append(r.errs, fmt.Sprintf(f, a...))
}
func (r *recorder) Error(a ...any)      { r.errs = append(r.errs, fmt.Sprint(a...)) }
func (r *recorder) Logf(string, ...any) {}

func failures(t *testing.T, name string) []string {
	e, rep := run(t, name)
	r := &recorder{TB: t}
	adversarial.Check(r, e, rep)
	return r.errs
}

func TestRegistryRejectsBadEntries(t *testing.T) {
	for name, e := range map[string]adversarial.Entry{
		"no dot":    {Name: "nodot", Call: func(any) (any, error) { return nil, nil }},
		"upper pkg": {Name: "Schema.F", Call: func(any) (any, error) { return nil, nil }},
		"no call":   {Name: "schema.F"},
		"duplicate": {Name: "selftest/ok.Marshal", Call: func(any) (any, error) { return nil, nil }},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Register accepted a bad entry", name)
				}
			}()
			adversarial.Register(e)
		}()
	}
	defer func() {
		if recover() == nil {
			t.Error("RegisterKinds accepted a duplicate name")
		}
	}()
	adversarial.RegisterKinds(adversarial.Kind{Name: "cyclic-map", Group: "x", JSON: adversarial.VerdictOK, Build: func() any { return nil }})
}

func TestEntriesAreSortedAndFindable(t *testing.T) {
	es := adversarial.Entries()
	for i := 1; i < len(es); i++ {
		if es[i-1].Name >= es[i].Name {
			t.Fatalf("Entries not sorted: %q before %q", es[i-1].Name, es[i].Name)
		}
	}
	if _, ok := adversarial.Lookup("selftest/nope.X"); ok {
		t.Error("Lookup found an unregistered entry")
	}
}

func TestRunAcceptsAWellBehavedEntry(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"selftest/ok.Marshal", "selftest/guarded.Walk"} {
		if errs := failures(t, name); len(errs) != 0 {
			t.Errorf("%s: well-behaved entry failed:\n%s", name, strings.Join(errs, "\n"))
		}
	}
}

func TestRunAttributesStackOverflowToTheKind(t *testing.T) {
	t.Parallel()
	_, rep := run(t, "selftest/unguarded.Walk")
	got := map[string]string{}
	for _, c := range rep.Crashes {
		got[c.Kind] = c.Reason
	}
	for _, kn := range []string{"cyclic-map", "cyclic-map-two-branch"} {
		if got[kn] != "stack overflow" {
			t.Errorf("unguarded walker: kind %q crash = %q, want \"stack overflow\" (crashes: %v)", kn, got[kn], got)
		}
	}
	for _, kn := range []string{"wide-map-10k", "named-string-map-key", "map-int-key"} {
		if _, ok := rep.Outcomes[kn]; !ok {
			t.Errorf("acyclic kind %q has no outcome: a crash on another kind must not hide it", kn)
		}
	}
	errs := failures(t, "selftest/unguarded.Walk")
	if len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), `kind "cyclic-map"`) {
		t.Errorf("Check did not name the crashing kind: %v", errs)
	}
}

func TestRunAttributesHangToTheKind(t *testing.T) {
	t.Parallel()
	_, rep := run(t, "selftest/hang.Spin")
	if len(rep.Crashes) != 1 || rep.Crashes[0].Kind != "cyclic-map" || rep.Crashes[0].Reason != "timeout" {
		t.Fatalf("hang attribution: %+v", rep.Crashes)
	}
	if _, ok := rep.Outcomes["wide-map-10k"]; !ok {
		t.Error("kinds after the hang were not run")
	}
}

// A spin burns CPU: the CPU bound (1 s here) ends it, long before the wall net.
func TestR111gRunEndsACPUSpinOnTheCPUBound(t *testing.T) {
	t.Parallel()
	e, _ := adversarial.Lookup("selftest/cpuspin.Spin")
	began := time.Now()
	rep, err := adversarial.Run(e, adversarial.RunOptions{PerKind: time.Second, WallNet: 40 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Crashes) != 1 || rep.Crashes[0].Kind != "cyclic-map" || rep.Crashes[0].Reason != "timeout" {
		t.Fatalf("spin not attributed: %+v", rep.Crashes)
	}
	if !strings.Contains(rep.Crashes[0].Tail, "of CPU") {
		t.Errorf("crash tail does not say the CPU bound was hit:\n%s", rep.Crashes[0].Tail)
	}
	if time.Since(began) > 30*time.Second {
		t.Errorf("the CPU bound did not end the spin before the wall net: %v", time.Since(began))
	}
	if _, ok := rep.Outcomes["wide-map-10k"]; !ok {
		t.Error("kinds after the spin were not run")
	}
}

// A call that takes longer than PerKind on the wall clock without using CPU
// passes: the bound is on CPU, so a starved runner cannot fail it.
func TestR111gRunDoesNotFailAKindThatIsOnlyWallSlow(t *testing.T) {
	t.Parallel()
	e, _ := adversarial.Lookup("selftest/wallslow.Sleep")
	rep, err := adversarial.Run(e, adversarial.RunOptions{PerKind: 500 * time.Millisecond, WallNet: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Crashes) != 0 || len(rep.Outcomes) != 2 {
		t.Fatalf("a wall-slow, CPU-free kind failed: crashes %+v outcomes %d", rep.Crashes, len(rep.Outcomes))
	}
}

// The wall net still ends a call that blocks without using CPU, with a message
// that names the deadlock.
func TestR111gRunWallNetEndsABlockedKindWithAClearMessage(t *testing.T) {
	t.Parallel()
	_, rep := run(t, "selftest/hang.Spin")
	if len(rep.Crashes) != 1 || !strings.Contains(rep.Crashes[0].Tail, "hang net") {
		t.Fatalf("blocked kind: %+v", rep.Crashes)
	}
}

func TestRunReportsPanics(t *testing.T) {
	t.Parallel()
	errs := strings.Join(failures(t, "selftest/ptrlen.Panic"), "\n")
	if !strings.Contains(errs, `panicked on kind "pointer-to-struct"`) || !strings.Contains(errs, "reproduce:") {
		t.Errorf("pointer panic (L60 shape) not reported with kind and reproduction:\n%s", errs)
	}
	errs = strings.Join(failures(t, "selftest/typednil.Panic"), "\n")
	if !strings.Contains(errs, `panicked on kind "typed-nil-pointer"`) {
		t.Errorf("typed nil panic (L16 shape) not reported:\n%s", errs)
	}
}

func TestCheckFailsWhenACycleIsSwallowed(t *testing.T) {
	t.Parallel()
	errs := strings.Join(failures(t, "selftest/swallow.Cycle"), "\n")
	if !strings.Contains(errs, `accepted cyclic kind "cyclic-map"`) {
		t.Errorf("a CycleError entry that swallows a cycle must fail:\n%s", errs)
	}
}

func TestSkipTableSkipsOnlyNamedKinds(t *testing.T) {
	t.Parallel()
	e, rep := run(t, "selftest/skipped.Walk")
	if len(rep.Skipped) != len(e.Skip) || len(rep.Crashes) != 0 {
		t.Errorf("skipped %d of %d, crashes %v", len(rep.Skipped), len(e.Skip), rep.Crashes)
	}
	if _, ok := rep.Outcomes["cyclic-map"]; ok {
		t.Error("a skipped kind was run")
	}
}

func TestCanonicalIsStable(t *testing.T) {
	t.Parallel()
	e, a := run(t, "selftest/ok.Marshal")
	b, err := adversarial.Run(e, quick())
	if err != nil {
		t.Fatal(err)
	}
	if string(a.Canonical()) != string(b.Canonical()) || len(a.Canonical()) == 0 {
		t.Errorf("Canonical output differs between runs:\n%s\nvs\n%s", a.Canonical(), b.Canonical())
	}
}

func TestMatrixRunsSelectedEntries(t *testing.T) {
	t.Parallel()
	adversarial.Matrix(t, adversarial.RunOptions{Only: []string{"selftest/ok.Marshal", "selftest/guarded.Walk"}})
}

func TestRunNeedsTheChildTest(t *testing.T) {
	t.Parallel()
	e, _ := adversarial.Lookup("selftest/ok.Marshal")
	_, err := adversarial.Run(e, adversarial.RunOptions{ChildTest: "TestNoSuchChild"})
	if err == nil || !strings.Contains(err.Error(), "TestNoSuchChild") {
		t.Errorf("a missing child test must give an error naming it, got %v", err)
	}
}

func TestFuzzBodyAppliesTheCyclePolicy(t *testing.T) {
	t.Parallel()
	e, _ := adversarial.Lookup("selftest/guarded.Walk")
	body := adversarial.FuzzBody(e)
	n := 0
	for _, k := range adversarial.BaseKinds() {
		if k.Heavy || (k.Group != adversarial.GroupMap && k.Group != adversarial.GroupSlice) {
			continue
		}
		body(t, adversarial.Seed(k.Name))
		n++
	}
	if n < 10 {
		t.Fatalf("only %d map/slice seeds exercised", n)
	}
}
