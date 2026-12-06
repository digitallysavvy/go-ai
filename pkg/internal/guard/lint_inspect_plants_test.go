package guard

import (
	"strings"
	"testing"
)

// The plants of the Inspect lints: every slip the round-1 verifier found, every
// spelling the rules close, and the clean twins. A plant is the body of a file
// that imports the standard packages below and this one.

const inspectHead = "package p\nimport (\n\"errors\"\n\"fmt\"\n\"context\"\n\"sync\"\n\"strings\"\n\"log\"\n\"log/slog\"\n\"" + guardPath + "\"\n)\nvar _ = errors.Is\nvar _ = fmt.Sprint\nvar _ context.Context\nvar _ sync.Mutex\nvar _ strings.Builder\nvar _ = log.Printf\nvar _ = slog.Error\ntype T struct{}\nfunc (*T) Error() string { return \"\" }\ntype S struct{ err error; mu sync.Mutex }\nfunc (*S) set(string) {}\nfunc (*S) lock() {}\nfunc (*S) unlock() {}\n"

func plantAnalysis(t *testing.T, name, src string, passThrough map[string]string) inspectAnalysis {
	t.Helper()
	return analyzeInspect(parseSources(t, map[string]string{name + ".go": inspectHead + src}), passThrough)
}

func count(a inspectAnalysis, cat string) int {
	n := 0
	for _, f := range a.finds {
		if f.cat == cat {
			n++
		}
	}
	return n
}

// slip is one planted site: the lint category that must flag it.
type slip struct{ cat, name, src string }

var inspectSlips = []slip{
	// use: a value use of an entry point
	{"use", "method-value", "func f() { g := guard.ErrorIs; _ = g }"},
	{"use", "inst-method-value", "func f(err error) { var n int; in := guard.Inspect[int]; in(nil, \"x\", err, func(e error) int { n = 1; return 0 }); _ = n }"},
	{"use", "as-argument", "func f(err error) { run(guard.ErrorText, err) }"},
	// (b): the read literal
	{"b", "assign", "func f(err error) { var n int; guard.Inspect(nil, \"x\", err, func(e error) int { n = 1; return n }) }"},
	{"b", "op-assign", "func f(err error) { n := 0; guard.Inspect(nil, \"x\", err, func(e error) int { n += 2; return 0 }) }"},
	{"b", "incdec", "func f(err error) { n := 0; guard.Inspect(nil, \"x\", err, func(e error) int { n++; return 0 }) }"},
	{"b", "field", "func f(err error, s *S) { guard.Inspect(nil, \"x\", err, func(e error) int { s.err = e; return 0 }) }"},
	{"b", "index", "func f(err error, m map[string]int) { guard.Inspect(nil, \"x\", err, func(e error) int { m[\"a\"] = 1; return 0 }) }"},
	{"b", "address", "func f(err error) { var t *T; guard.Inspect(nil, \"x\", err, func(e error) bool { return errors.As(e, &t) }) }"},
	{"b", "unresolved", "func f(err error, r func(error) int) { guard.Inspect(nil, \"x\", err, r) }"},
	{"b", "named-function", "func f(err error) { guard.Inspect(nil, \"x\", err, readIt) }\nfunc readIt(e error) int { return 1 }"},
	{"b", "named-calls-writer", "func f(err error) { guard.Inspect(nil, \"x\", err, readIt) }\nvar g int\nfunc setG() { g = 1 }\nfunc readIt(e error) int { setG(); return 0 }"},
	{"b", "star", "func f(err error, p *int) { guard.Inspect(nil, \"x\", err, func(e error) int { *p = 1; return 0 }) }"},
	{"b", "inst-write", "func f(err error) { var n int; guard.Inspect[int](nil, \"x\", err, func(e error) int { n = 1; return 0 }); _ = n }"},
	{"b", "chan-send", "func f(err error, ch chan int) { guard.Inspect(nil, \"x\", err, func(e error) int { ch <- 1; return 0 }) }"},
	{"b", "ptr-method", "func f(err error) { var b strings.Builder; guard.Inspect(nil, \"x\", err, func(e error) int { b.WriteString(e.Error()); return 0 }); _ = b.String() }"},
	{"b", "copy-into", "func f(err error, buf []byte) { guard.Inspect(nil, \"x\", err, func(e error) int { return copy(buf, e.Error()) }) }"},
	{"b", "delete-map", "func f(err error, m map[string]int) { guard.Inspect(nil, \"x\", err, func(e error) int { delete(m, \"k\"); return 0 }) }"},
	{"b", "as-through-ptr", "func f(err error) { var t *T; p := &t; guard.Inspect(nil, \"x\", err, func(e error) bool { return errors.As(e, p) }); _ = t }"},
	{"b", "shadow", "func f(err error) { var n int; guard.Inspect(nil, \"x\", err, func(e error) int { if e == nil { n := 2; _ = n }; n = 1; return 0 }); _ = n }"},
	{"b", "method-on-captured-struct", "func f(err error, s *S) { guard.Inspect(nil, \"x\", err, func(e error) int { s.set(e.Error()); return 0 }) }"},
	{"b", "captured-struct-read", "func f(err error, s S) { guard.Inspect(nil, \"x\", err, func(e error) bool { return s.err == e }) }"},
	{"b", "captured-method-on-error", "func f(err error, other error) { guard.Inspect(nil, \"x\", err, func(e error) string { return other.Error() }) }"},
	{"b", "captured-func", "func f(err error, g func() int) { guard.Inspect(nil, \"x\", err, func(e error) int { return g() }) }"},
	{"b", "goroutine-writes", "func f(err error) { var n int; guard.Inspect(nil, \"x\", err, func(e error) int { go func() { n = 1 }(); return 0 }); _ = n }"},
	// (c): the inspected error, elsewhere in the function
	{"c", "errors-is", "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); _ = errors.Is(err, nil) }"},
	{"c", "errors-as", "func f(err error) { guard.ErrorIs(nil, \"x\", err, nil); var t *T; _ = errors.As(err, &t) }"},
	{"c", "unwrap", "func f(err error) { guard.Inspect(nil, \"x\", err, func(e error) int { return 0 }); _ = errors.Unwrap(err) }"},
	{"c", "error-method", "func f(err error) string { guard.Inspect(nil, \"x\", err, func(e error) int { return 0 }); return err.Error() }"},
	{"c", "fmt-verb", "func f(err error) error { guard.ErrorText(nil, \"x\", err, \"\"); return fmt.Errorf(\"w: %w\", err) }"},
	{"c", "field-err", "func f(s *S) { guard.ErrorText(nil, \"x\", s.err, \"\"); _ = s.err.Error() }"},
	{"c", "other-closure", "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); go func() { _ = errors.Is(err, nil) }() }"},
	{"c", "before", "func f(err error) { _ = errors.Is(err, nil); guard.ErrorText(nil, \"x\", err, \"\") }"},
	{"c", "inst-error", "func f(err error) string { guard.Inspect[int](nil, \"x\", err, func(error) int { return 0 }); return err.Error() }"},
	{"c", "alias", "func f(err error) string { guard.ErrorText(nil, \"x\", err, \"\"); e2 := err; return e2.Error() }"},
	{"c", "method-value", "func f(err error) string { guard.ErrorText(nil, \"x\", err, \"\"); s := err.Error; return s() }"},
	{"c", "helper", "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); logIt(err) }\nfunc logIt(e error) { println(e.Error()) }"},
	{"c", "log-printf", "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); log.Printf(\"%v\", err) }"},
	{"c", "slog", "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); slog.Error(\"failed\", \"err\", err) }"},
	{"c", "type-assert-method", "func f(err error) bool { guard.ErrorText(nil, \"x\", err, \"\"); te, ok := err.(interface{ Timeout() bool }); return ok && te.Timeout() }"},
	{"c", "errors-as-interface", "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); var ne interface{ Timeout() bool }; _ = errors.As(err, &ne) }"},
	{"c", "go-statement", "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\"); go report(err) }"},
	// (d): locks
	{"d", "lock-unlock", "func f(mu *sync.Mutex, err error) { mu.Lock(); guard.ErrorText(nil, \"x\", err, \"\"); mu.Unlock() }"},
	{"d", "deferred", "func f(mu *sync.Mutex, err error) { mu.Lock(); defer mu.Unlock(); guard.ErrorText(nil, \"x\", err, \"\") }"},
	{"d", "rlock", "func f(mu *sync.RWMutex, err error) { mu.RLock(); _, _ = guard.ErrorIs(nil, \"x\", err, nil); mu.RUnlock() }"},
	{"d", "nested-block", "func f(mu *sync.Mutex, err error) { mu.Lock(); if err != nil { guard.ErrorText(nil, \"x\", err, \"\") }; mu.Unlock() }"},
	{"d", "field-lock", "func f(s *S, err error) { s.mu.Lock(); guard.ErrorText(nil, \"x\", err, \"\"); s.mu.Unlock() }"},
	{"d", "lock-in-if", "func f(mu *sync.Mutex, c bool, err error) { if c { mu.Lock() }; guard.ErrorText(nil, \"x\", err, \"\"); if c { mu.Unlock() } }"},
	{"d", "once", "func f(once *sync.Once, err error) { once.Do(func() { guard.ErrorText(nil, \"x\", err, \"\") }) }"},
	{"d", "once-func", "var g = sync.OnceFunc(func() { guard.ErrorText(nil, \"x\", nil, \"\") })"},
	{"d", "chan-lock", "func f(sem chan struct{}, err error) { sem <- struct{}{}; guard.ErrorText(nil, \"x\", err, \"\"); <-sem }"},
	{"d", "lock-helper", "func f(s *S, err error) { s.lock(); guard.ErrorText(nil, \"x\", err, \"\"); s.unlock() }"},
	{"d", "inst-under-lock", "func f(mu *sync.Mutex, err error) { mu.Lock(); guard.Inspect[int](nil, \"x\", err, func(error) int { return 0 }); mu.Unlock() }"},
	{"d", "unlock-only-in-branch", "func f(mu *sync.Mutex, c bool, err error) { mu.Lock(); if c { mu.Unlock(); return }; guard.ErrorText(nil, \"x\", err, \"\"); mu.Unlock() }"},
}

// ctxSlips are the sites whose ctx never ends: the row must say "unbounded:".
var ctxSlips = []slip{
	{"a", "nil", "func f(err error) { guard.ErrorText(nil, \"x\", err, \"\") }"},
	{"a", "background", "func f(err error) { guard.ErrorText(context.Background(), \"x\", err, \"\") }"},
	{"a", "todo", "func f(err error) { guard.ErrorText(context.TODO(), \"x\", err, \"\") }"},
	{"a", "inst-background", "func f(err error) { guard.Inspect[int](context.Background(), \"x\", err, func(error) int { return 0 }) }"},
	{"a", "bg-variable", "func f(err error) { bg := context.Background(); guard.ErrorText(bg, \"x\", err, \"\") }"},
	{"a", "var-decl", "func f(err error) { var bg = context.TODO(); guard.ErrorText(bg, \"x\", err, \"\") }"},
	{"a", "zero-ctx", "func f(err error) { var c context.Context; guard.ErrorText(c, \"x\", err, \"\") }"},
	{"a", "without-cancel", "func f(ctx context.Context, err error) { guard.ErrorText(context.WithoutCancel(ctx), \"x\", err, \"\") }"},
	{"a", "without-cancel-var", "func f(ctx context.Context, err error) { run := context.WithoutCancel(ctx); guard.ErrorText(run, \"x\", err, \"\") }"},
	{"a", "with-value-bg", "func f(err error) { guard.ErrorText(context.WithValue(context.Background(), 1, 2), \"x\", err, \"\") }"},
	{"a", "reassigned-bg", "func f(ctx context.Context, err error) { c := ctx; c = context.Background(); _ = c; var d = context.Background(); guard.ErrorText(d, \"x\", err, \"\") }"},
}

// cleanTwins must produce no finding of any kind.
var cleanTwins = []slip{
	{"", "returns", "func f(err error) { guard.Inspect(context.Background(), \"x\", err, func(e error) int { n := 0; n++; return n }) }"},
	{"", "local-as", "func f(ctx context.Context, err error) bool { b, _ := guard.Inspect(ctx, \"x\", err, func(e error) bool { var t *T; return errors.As(e, &t) }); return b }"},
	{"", "param-reuse", "func f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) bool { e = errors.Unwrap(e); return e == nil }) }"},
	{"", "captured-basic-read", "func f(ctx context.Context, err error, limit int, name string, target error) { guard.Inspect(ctx, \"x\", err, func(e error) bool { return len(e.Error()) > limit && name != \"\" && errors.Is(e, target) }) }"},
	{"", "inst-clean", "func f(ctx context.Context, err error) int { v, _ := guard.Inspect[int](ctx, \"x\", err, func(e error) int { return len(e.Error()) }); return v }"},
	{"", "inside-closure", "func f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) bool { return errors.Is(e, nil) && e.Error() != \"\" }) }"},
	{"", "other-error", "func f(ctx context.Context, err, other error) { guard.ErrorText(ctx, \"x\", err, \"\"); _ = errors.Is(other, nil); _ = other.Error() }"},
	{"", "no-inspect", "func f(err error) { _ = errors.Is(err, nil); mu := &sync.Mutex{}; mu.Lock(); mu.Unlock() }"},
	{"", "inside-same-var", "func f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(error) int { return len(fmt.Sprint(err)) }) }"},
	{"", "pass-return", "func f(ctx context.Context, err error) error { _ = guard.ErrorText(ctx, \"x\", err, \"\"); return err }"},
	{"", "pass-return-pair", "func f(ctx context.Context, key string, err error) (string, error) { _, _ = guard.ErrorIs(ctx, \"x\", err, nil); return key, err }"},
	{"", "pass-field", "func f(ctx context.Context, s *S, err error) { _ = guard.ErrorText(ctx, \"x\", err, \"\"); s.err = err }"},
	{"", "pass-struct", "func f(ctx context.Context, err error) *S { _ = guard.ErrorText(ctx, \"x\", err, \"\"); return &S{err: err} }"},
	{"", "pass-nil-compare", "func f(ctx context.Context, err error) bool { _ = guard.ErrorText(ctx, \"x\", err, \"\"); return err != nil }"},
	{"", "pass-chan", "func f(ctx context.Context, err error, ch chan error) { _ = guard.ErrorText(ctx, \"x\", err, \"\"); ch <- err }"},
	{"", "pass-named-result", "func f(ctx context.Context, in error) (err error) { _ = guard.ErrorText(ctx, \"x\", in, \"\"); err = in; return }"},
	{"", "second-site-same-err", "func f(ctx context.Context, err error) { _ = guard.ErrorText(ctx, \"x\", err, \"\"); _, _ = guard.ErrorIs(ctx, \"y\", err, nil) }"},
	{"", "field-pass", "func f(ctx context.Context, s *S) error { _ = guard.ErrorText(ctx, \"x\", s.err, \"\"); return s.err }"},
	{"", "after-unlock", "func f(ctx context.Context, mu *sync.Mutex, err error) { mu.Lock(); x := 1; _ = x; mu.Unlock(); guard.ErrorText(ctx, \"x\", err, \"\") }"},
	{"", "before-lock", "func f(ctx context.Context, mu *sync.Mutex, err error) { guard.ErrorText(ctx, \"x\", err, \"\"); mu.Lock(); mu.Unlock() }"},
	{"", "other-func", "func f(mu *sync.Mutex) { mu.Lock(); defer mu.Unlock() }\nfunc g(ctx context.Context, err error) { guard.ErrorText(ctx, \"x\", err, \"\") }"},
	{"", "lock-in-closure-not-this", "func f(ctx context.Context, mu *sync.Mutex, err error) { go func() { mu.Lock(); mu.Unlock() }(); guard.ErrorText(ctx, \"x\", err, \"\") }"},
	{"", "bounded-ctx", "func f(ctx context.Context, err error) { c, cancel := context.WithCancel(ctx); defer cancel(); guard.ErrorText(c, \"x\", err, \"\") }"},
}

// outsideTheLints are slips the lints cannot see. Each is documented in the
// package doc ("Outside the lints") with its reason; the test pins that they are
// still not seen, so a lint that learns one must update the doc too.
var outsideTheLints = []slip{
	{"d", "caller-holds", "func g(mu *sync.Mutex, err error) { mu.Lock(); f(err); mu.Unlock() }\nfunc f(err error) { guard.ErrorText(context.Background(), \"x\", err, \"\") }"},
	{"b", "literal-calls-writer", "var g int\nfunc setG() { g = 1 }\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { setG(); return 0 }) }"},
	{"c", "caller-formats", "func f(ctx context.Context, err error) error { _ = guard.ErrorText(ctx, \"x\", err, \"\"); return err }\nfunc g(ctx context.Context, err error) { e := f(ctx, err); println(e.Error()) }"},
}

func TestGuardLintInspectPlanted(t *testing.T) {
	for _, s := range inspectSlips {
		a := plantAnalysis(t, "slip", s.src, nil)
		if n := count(a, s.cat); n == 0 {
			t.Errorf("SLIP (%s) %s: not found; findings %v", s.cat, s.name, a.finds)
		}
	}
	for _, s := range ctxSlips {
		a := plantAnalysis(t, "slip", s.src, nil)
		bounded := map[string]inspectRow{"slip.go:f": {1, "the request ctx", "fail-closed", "r"}}
		unbounded := map[string]inspectRow{"slip.go:f": {1, "unbounded: the caller waits", "fail-closed", "r"}}
		if len(a.sites) != 1 || !a.sites[0].unbounded {
			t.Errorf("ctx slip %s: not seen as unbounded: %+v", s.name, a.sites)
		}
		if got := lintInspectRows(bounded, a.sites); len(got) != 1 || !strings.Contains(got[0], "unbounded") {
			t.Errorf("ctx slip %s with a bounded row: %v", s.name, got)
		}
		if got := lintInspectRows(unbounded, a.sites); len(got) != 0 {
			t.Errorf("ctx slip %s with an unbounded row: %v", s.name, got)
		}
	}
	for _, s := range cleanTwins {
		a := plantAnalysis(t, "clean", s.src, nil)
		if len(a.finds) != 0 {
			t.Errorf("clean twin %s: unexpected findings %v", s.name, a.finds)
		}
		sites := a.sites
		rows := map[string]inspectRow{}
		for _, r := range sites {
			rows[r.file+":"+r.fn] = inspectRow{0, "the turn", "fail-closed", "r"}
		}
		for k, r := range rows {
			n := 0
			for _, st := range sites {
				if st.file+":"+st.fn == k {
					n++
				}
			}
			r.n = n
			rows[k] = r
		}
		for _, m := range lintInspectRows(rows, sites) {
			if !strings.Contains(m, "unbounded") {
				t.Errorf("clean twin %s: row finding %s", s.name, m)
			}
		}
	}
	for _, s := range outsideTheLints {
		a := plantAnalysis(t, "slip", s.src, nil)
		if n := count(a, s.cat); n != 0 {
			t.Errorf("%s (%s) is documented as outside the lints but the lint now sees it: update the package doc", s.name, s.cat)
		}
	}
}

// TestGuardLintInspectRows: the (a) table rules on planted rows.
func TestGuardLintInspectRows(t *testing.T) {
	src := "func f(ctx context.Context, err error) { guard.ErrorText(ctx, \"x\", err, \"\") }"
	a := plantAnalysis(t, "bad-a", src, nil)
	key := "bad-a.go:f"
	cases := []struct {
		name string
		rows map[string]inspectRow
		want int
	}{
		{"no-row", nil, 1},
		{"wrong-count", map[string]inspectRow{key: {2, "ctx of the turn", "fail-closed", "r"}}, 1},
		{"stale-row", map[string]inspectRow{"bad-a.go:gone": {1, "ctx", "fixed-text", "r"}, key: {1, "turn", "fail-closed", "r"}}, 1},
		{"unbounded-but-bounded", map[string]inspectRow{key: {1, "unbounded: because", "fail-closed", "r"}}, 1},
		{"ok", map[string]inspectRow{key: {1, "the turn's ctx", "fail-closed", "r"}}, 0},
	}
	for _, c := range cases {
		if got := lintInspectRows(c.rows, a.sites); len(got) != c.want {
			t.Errorf("%s: %d findings, want %d: %v", c.name, len(got), c.want, got)
		}
	}
}

// TestGuardLintInspectPassThroughList: a function on the pass-through list may
// take the inspected error; the same call elsewhere is a finding.
func TestGuardLintInspectPassThroughList(t *testing.T) {
	src := "func f(ctx context.Context, err error) { guard.ErrorText(ctx, \"x\", err, \"\"); keep(err) }\nfunc keep(error) {}"
	if a := plantAnalysis(t, "pt", src, nil); count(a, "c") != 1 {
		t.Errorf("not on the list: %v", a.finds)
	}
	if a := plantAnalysis(t, "pt", src, map[string]string{"p.keep": "stores it"}); count(a, "c") != 0 {
		t.Errorf("on the list: %v", a.finds)
	}
}
