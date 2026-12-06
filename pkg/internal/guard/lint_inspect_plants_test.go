package guard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The plants of the Inspect lints: every slip the verifiers found, every
// spelling the rules close, the clean twins, and what is outside the rules. A
// plant is the body of a file that imports the packages below and this one.

const inspectHead = `package p
import (
"errors"
"fmt"
"context"
"sync"
"strings"
"log"
"log/slog"
"io"
harnessutil "example.com/x/harnessutil"
"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)
var _ = errors.Is
var _ = fmt.Sprint
var _ context.Context
var _ sync.Mutex
var _ strings.Builder
var _ = log.Printf
var _ = slog.Error
var _ = io.EOF
var _ = harnessutil.Cache
type T struct{}
func (*T) Error() string { return "" }
type S struct{ err error; mu sync.Mutex }
func (*S) set(string) {}
func (*S) lock() {}
func (*S) unlock() {}
type Fault2 struct{}
func (*Fault2) Error() string { return "" }
func two() (int, error) { return 0, nil }
`

func plantAnalysis(t *testing.T, name, src string) inspectAnalysis {
	t.Helper()
	return analyzeInspect(parseSources(t, map[string]string{name + ".go": inspectHead + src}))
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
	{"use", "method-value", `func f() { g := guard.ErrorIs; _ = g }`},
	{"use", "inst-method-value", `func f(err error) { in := guard.Inspect[int]; in(nil, "x", err, func(e error) int { return 0 }) }`},
	{"use", "as-argument", `func f(err error) { run(guard.ErrorText, err) }`},
	{"use", "inspectwith-value", `func f() { g := guard.InspectWith[int, int]; _ = g }`},
	// (b): the read literal captures nothing function-local
	{"b", "assign", `func f(err error) { var n int; guard.Inspect(nil, "x", err, func(e error) int { n = 1; return n }) }`},
	{"b", "op-assign", `func f(err error) { n := 0; guard.Inspect(nil, "x", err, func(e error) int { n += 2; return 0 }) }`},
	{"b", "incdec", `func f(err error) { n := 0; guard.Inspect(nil, "x", err, func(e error) int { n++; return 0 }) }`},
	{"b", "field", `func f(err error, s *S) { guard.Inspect(nil, "x", err, func(e error) int { s.err = e; return 0 }) }`},
	{"b", "index", `func f(err error, m map[string]int) { guard.Inspect(nil, "x", err, func(e error) int { m["a"] = 1; return 0 }) }`},
	{"b", "address", `func f(err error) { var t *T; guard.Inspect(nil, "x", err, func(e error) bool { return errors.As(e, &t) }) }`},
	{"b", "unresolved", `func f(err error, r func(error) int) { guard.Inspect(nil, "x", err, r) }`},
	{"b", "named-function", "func f(err error) { guard.Inspect(nil, \"x\", err, readIt) }\nfunc readIt(e error) int { return 1 }"},
	{"b", "star", `func f(err error, p *int) { guard.Inspect(nil, "x", err, func(e error) int { *p = 1; return 0 }) }`},
	{"b", "inst-write", `func f(err error) { var n int; guard.Inspect[int](nil, "x", err, func(e error) int { n = 1; return 0 }); _ = n }`},
	{"b", "chan-send", `func f(err error, ch chan int) { guard.Inspect(nil, "x", err, func(e error) int { ch <- 1; return 0 }) }`},
	{"b", "ptr-method", `func f(err error) { var b strings.Builder; guard.Inspect(nil, "x", err, func(e error) int { b.WriteString(e.Error()); return 0 }); _ = b.String() }`},
	{"b", "copy-into", `func f(err error, buf []byte) { guard.Inspect(nil, "x", err, func(e error) int { return copy(buf, e.Error()) }) }`},
	{"b", "delete-map", `func f(err error, m map[string]int) { guard.Inspect(nil, "x", err, func(e error) int { delete(m, "k"); return 0 }) }`},
	{"b", "as-through-ptr", `func f(err error) { var t *T; p := &t; guard.Inspect(nil, "x", err, func(e error) bool { return errors.As(e, p) }); _ = t }`},
	{"b", "shadow", `func f(err error) { var n int; guard.Inspect(nil, "x", err, func(e error) int { if e == nil { n := 2; _ = n }; n = 1; return 0 }); _ = n }`},
	{"b", "method-on-captured-struct", `func f(err error, s *S) { guard.Inspect(nil, "x", err, func(e error) int { s.set(e.Error()); return 0 }) }`},
	{"b", "captured-struct-read", `func f(err error, s S) { guard.Inspect(nil, "x", err, func(e error) bool { return s.err == e }) }`},
	{"b", "captured-method-on-error", `func f(err error, other error) { guard.Inspect(nil, "x", err, func(e error) string { return other.Error() }) }`},
	{"b", "captured-func", `func f(err error, g func() int) { guard.Inspect(nil, "x", err, func(e error) int { return g() }) }`},
	{"b", "goroutine-writes", `func f(err error) { var n int; guard.Inspect(nil, "x", err, func(e error) int { go func() { n = 1 }(); return 0 }); _ = n }`},
	{"b", "captured-int-written-after", `func f(err error) { n := 1; guard.Inspect(nil, "x", err, func(e error) bool { return n == 1 }); n = 2 }`},
	{"b", "captured-error-written-after", `func f(err error, target error) { guard.Inspect(nil, "x", err, func(e error) bool { return errors.Is(e, target) }); target = nil }`},
	{"b", "captured-string-read", `func f(err error, name string) { guard.Inspect(nil, "x", err, func(e error) bool { return name != "" }) }`},
	{"b", "captured-err-param", `func f(err error) { guard.Inspect(nil, "x", err, func(e error) string { return err.Error() }) }`},
	{"b", "pkg-var-write", "var gv int\nfunc f(err error) { guard.Inspect(nil, \"x\", err, func(e error) int { gv = 1; return 0 }) }"},
	{"b", "pkg-var-address", "var gv int\nfunc f(err error) { guard.Inspect(nil, \"x\", err, func(e error) *int { return &gv }) }"},
	{"b", "pkg-var-method", "var gb strings.Builder\nfunc f(err error) { guard.Inspect(nil, \"x\", err, func(e error) int { gb.WriteString(\"x\"); return 0 }) }"},
	{"b", "with-pointer-arg", `func f(err error) { var n int; guard.InspectWith(nil, "x", err, &n, func(e error, p *int) int { return *p }) }`},
	{"b", "with-slice-arg", `func f(err error, b []byte) { guard.InspectWith(nil, "x", err, b, func(e error, p []byte) int { return len(p) }) }`},
	{"b", "with-map-arg", `func f(err error, m map[string]int) { guard.InspectWith(nil, "x", err, m, func(e error, p map[string]int) int { return len(p) }) }`},
	{"b", "with-chan-arg", `func f(err error, c chan int) { guard.InspectWith(nil, "x", err, c, func(e error, p chan int) int { return 0 }) }`},
	{"b", "with-func-arg", `func f(err error, g func()) { guard.InspectWith(nil, "x", err, g, func(e error, p func()) int { return 0 }) }`},
	{"b", "with-struct-with-pointer", `func f(err error, s S) { guard.InspectWith(nil, "x", err, struct{ p *int }{}, func(e error, a struct{ p *int }) int { return 0 }) }`},
	{"b", "with-captures-too", `func f(err error, name string) { guard.InspectWith(nil, "x", err, 1, func(e error, a int) bool { return name == "" }) }`},
	{"b", "with-named-read", "func f(err error) { guard.InspectWith(nil, \"x\", err, 1, readW) }\nfunc readW(e error, a int) int { return a }"},
	// (c): the inspected identifier, after the call
	{"c", "errors-is", `func f(err error) { guard.ErrorText(nil, "x", err, ""); _ = errors.Is(err, nil) }`},
	{"c", "errors-as", `func f(err error) { guard.ErrorIs(nil, "x", err, nil); var t *T; _ = errors.As(err, &t) }`},
	{"c", "unwrap", `func f(err error) { guard.Inspect(nil, "x", err, func(e error) int { return 0 }); _ = errors.Unwrap(err) }`},
	{"c", "join", `func f(err, o error) error { guard.ErrorText(nil, "x", err, ""); return errors.Join(err, o) }`},
	{"c", "error-method", `func f(err error) string { guard.Inspect(nil, "x", err, func(e error) int { return 0 }); return err.Error() }`},
	{"c", "fmt-verb", `func f(err error) error { guard.ErrorText(nil, "x", err, ""); return fmt.Errorf("w: %w", err) }`},
	{"c", "other-closure", `func f(err error) { guard.ErrorText(nil, "x", err, ""); go func() { _ = errors.Is(err, nil) }() }`},
	{"c", "inst-error", `func f(err error) string { guard.Inspect[int](nil, "x", err, func(error) int { return 0 }); return err.Error() }`},
	{"c", "method-value", `func f(err error) string { guard.ErrorText(nil, "x", err, ""); s := err.Error; return s() }`},
	{"c", "log-printf", `func f(err error) { guard.ErrorText(nil, "x", err, ""); log.Printf("%v", err) }`},
	{"c", "slog", `func f(err error) { guard.ErrorText(nil, "x", err, ""); slog.Error("failed", "err", err) }`},
	{"c", "type-assert-method", `func f(err error) bool { guard.ErrorText(nil, "x", err, ""); te, ok := err.(interface{ Timeout() bool }); return ok && te.Timeout() }`},
	{"c", "type-switch", `func f(err error) { guard.ErrorText(nil, "x", err, ""); switch err.(type) { case *T: } }`},
	{"c", "errors-as-interface", `func f(err error) { guard.ErrorText(nil, "x", err, ""); var ne interface{ Timeout() bool }; _ = errors.As(err, &ne) }`},
	{"c", "with-variant", `func f(err error) string { guard.InspectWith(nil, "x", err, 1, func(e error, a int) int { return a }); return err.Error() }`},
	{"c", "nested-after", `func f(err error) { guard.ErrorText(nil, "x", err, ""); if true { fmt.Println(err) } }`},
	// (d): locks
	{"d", "lock-unlock", `func f(mu *sync.Mutex, err error) { mu.Lock(); guard.ErrorText(nil, "x", err, ""); mu.Unlock() }`},
	{"d", "deferred", `func f(mu *sync.Mutex, err error) { mu.Lock(); defer mu.Unlock(); guard.ErrorText(nil, "x", err, "") }`},
	{"d", "rlock", `func f(mu *sync.RWMutex, err error) { mu.RLock(); _, _ = guard.ErrorIs(nil, "x", err, nil); mu.RUnlock() }`},
	{"d", "nested-block", `func f(mu *sync.Mutex, err error) { mu.Lock(); if err != nil { guard.ErrorText(nil, "x", err, "") }; mu.Unlock() }`},
	{"d", "field-lock", `func f(s *S, err error) { s.mu.Lock(); guard.ErrorText(nil, "x", err, ""); s.mu.Unlock() }`},
	{"d", "lock-in-if", `func f(mu *sync.Mutex, c bool, err error) { if c { mu.Lock() }; guard.ErrorText(nil, "x", err, ""); if c { mu.Unlock() } }`},
	{"d", "once", `func f(once *sync.Once, err error) { once.Do(func() { guard.ErrorText(nil, "x", err, "") }) }`},
	{"d", "once-func", `var g = sync.OnceFunc(func() { guard.ErrorText(nil, "x", nil, "") })`},
	{"d", "inst-under-lock", `func f(mu *sync.Mutex, err error) { mu.Lock(); guard.Inspect[int](nil, "x", err, func(error) int { return 0 }); mu.Unlock() }`},
	{"d", "unlock-only-in-branch", `func f(mu *sync.Mutex, c bool, err error) { mu.Lock(); if c { mu.Unlock(); return }; guard.ErrorText(nil, "x", err, ""); mu.Unlock() }`},
	{"d", "lock-in-case-clause", `func f(mu *sync.Mutex, c bool, err error) { switch { case c: mu.Lock(); guard.ErrorText(nil, "x", err, ""); mu.Unlock() } }`},
	{"d", "lock-in-type-switch", `func f(mu *sync.Mutex, v any, err error) { switch v.(type) { case int: mu.Lock(); defer mu.Unlock(); guard.ErrorText(nil, "x", err, "") } }`},
	{"d", "lock-in-select-clause", `func f(mu *sync.Mutex, ch chan int, err error) { select { case <-ch: mu.Lock(); guard.ErrorText(nil, "x", err, ""); mu.Unlock() } }`},
	{"d", "inspectwith-under-lock", `func f(mu *sync.Mutex, err error) { mu.Lock(); guard.InspectWith(nil, "x", err, 1, func(e error, a int) int { return a }); mu.Unlock() }`},
	// round 4
	{"b", "pkg-var-read-written-after", "var gm int\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { return gm }); gm = 2 }"},
	{"b", "pkg-index-write", "var gs = []int{0}\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { gs[0] = 1; return 0 }) }"},
	{"b", "pkg-map-write", "var gmap = map[string]int{}\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { gmap[\"k\"] = 1; return 0 }) }"},
	{"b", "pkg-star-write", "var gp = new(int)\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { *gp = 1; return 0 }) }"},
	{"b", "pkg-delete", "var gmap = map[string]int{}\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { delete(gmap, \"k\"); return 0 }) }"},
	{"b", "pkg-clear", "var gmap = map[string]int{}\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { clear(gmap); return 0 }) }"},
	{"b", "pkg-copy-into", "var gbuf = make([]byte, 4)\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { return copy(gbuf, e.Error()) }) }"},
	{"b", "pkg-index-incdec", "var gs = []int{0}\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { gs[0]++; return 0 }) }"},
	{"b", "pkg-error-assigned-elsewhere", "var gerr error = &T{}\nfunc set(e error) { gerr = e }\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) bool { return errors.Is(e, gerr) }) }"},
	{"b", "pkg-error-assigned-in-literal", "var gerr error = &T{}\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { gerr = e; return 0 }) }"},
	{"b", "error-arg-holds-pointer", "type B struct{ n int }\nfunc (*B) Error() string { return \"\" }\nfunc f(ctx context.Context, err error) { b := &B{}; guard.InspectWith(ctx, \"x\", err, error(b), func(e error, a error) int { return a.(*B).n }); b.n = 2 }"},
	{"b", "with-error-target", `func f(ctx context.Context, err, target error) bool { b, _ := guard.InspectWith(ctx, "x", err, target, func(e error, t error) bool { return errors.Is(e, t) }); return b }`},
	{"b", "interface-arg", `func f(ctx context.Context, err error, v any) { guard.InspectWith(ctx, "x", err, v, func(e error, a any) int { return 0 }) }`},
	{"b", "struct-with-error-field", "type opts struct{ e error }\nfunc f(ctx context.Context, err error, o opts) { guard.InspectWith(ctx, \"x\", err, o, func(e error, a opts) int { return 0 }) }"},
	{"c", "logger-method", `func f(ctx context.Context, err error, l *log.Logger) { guard.ErrorText(ctx, "x", err, ""); l.Printf("%v", err) }`},
	{"c", "slog-logger-method", `func f(ctx context.Context, err error, l *slog.Logger) { guard.ErrorText(ctx, "x", err, ""); l.Error("m", "err", err) }`},
	{"c", "slog-any", `func f(ctx context.Context, err error) slog.Attr { guard.ErrorText(ctx, "x", err, ""); return slog.Any("err", err) }`},
	{"d", "iife-under-lock", `func f(ctx context.Context, mu *sync.Mutex, err error) { mu.Lock(); func() { guard.ErrorText(ctx, "x", err, "") }(); mu.Unlock() }`},
	{"d", "lock-inside-iife", `func f(ctx context.Context, mu *sync.Mutex, err error) { func() { mu.Lock(); guard.ErrorText(ctx, "x", err, ""); mu.Unlock() }() }`},
	{"d", "deferred-literal-before-unlock", `func f(ctx context.Context, mu *sync.Mutex, err error) { mu.Lock(); defer mu.Unlock(); defer func() { guard.ErrorText(ctx, "x", err, "") }() }`},
	{"d", "labeled-lock", "func f(ctx context.Context, mu *sync.Mutex, err error) {\nL:\n\tmu.Lock()\n\tguard.ErrorText(ctx, \"x\", err, \"\")\n\tmu.Unlock()\n\tgoto L\n}"},
	{"d", "trylock", `func f(ctx context.Context, mu *sync.Mutex, err error) { if mu.TryLock() { guard.ErrorText(ctx, "x", err, ""); mu.Unlock() } }`},
	{"d", "trylock-false-return", `func f(ctx context.Context, mu *sync.Mutex, err error) { if !mu.TryLock() { return }; guard.ErrorText(ctx, "x", err, ""); mu.Unlock() }`},
	{"d", "trylock-var", `func f(ctx context.Context, mu *sync.Mutex, err error) { ok := mu.TryLock(); if ok { guard.ErrorText(ctx, "x", err, ""); mu.Unlock() } }`},
	{"d", "trylock-stmt", `func f(ctx context.Context, mu *sync.Mutex, err error) { mu.TryLock(); guard.ErrorText(ctx, "x", err, ""); mu.Unlock() }`},
	{"d", "trylock-and", `func f(ctx context.Context, mu *sync.Mutex, ok bool, err error) { if ok && mu.TryLock() { guard.ErrorText(ctx, "x", err, ""); mu.Unlock() } }`},
	{"d", "trylock-init", `func f(ctx context.Context, mu *sync.Mutex, err error) { if ok := mu.TryLock(); ok { guard.ErrorText(ctx, "x", err, ""); mu.Unlock() } }`},
	{"b", "imported-nonerror-write-index", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { harnessutil.Cache["k"] = 1; return 0 }) }`},
	{"b", "imported-assign", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { harnessutil.Cache = nil; return 0 }) }`},
	{"b", "imported-opassign", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { harnessutil.N += 2; return 0 }) }`},
	{"b", "imported-incdec", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { harnessutil.N++; return 0 }) }`},
	{"b", "imported-address", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) *int { return &harnessutil.N }) }`},
	{"b", "imported-field-write", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { harnessutil.Cfg.N = 1; return 0 }) }`},
	{"b", "imported-delete", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { delete(harnessutil.Cache, "k"); return 0 }) }`},
	{"b", "imported-clear", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { clear(harnessutil.Cache); return 0 }) }`},
	{"b", "imported-copy", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { return copy(harnessutil.Buf, e.Error()) }) }`},
	{"b", "imported-std-var-read", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) bool { return io.Discard != nil }) }`},
	{"b", "imported-error-assigned-here", "func g() { io.EOF = nil }\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) bool { return e == io.EOF }) }"},
	{"b", "imported-error-address-here", "func g() *error { return &io.EOF }\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) bool { return e == io.EOF }) }"},
	{"d", "embedded-mutex", "type E struct{ sync.Mutex }\nfunc f(ctx context.Context, e *E, err error) { e.Lock(); guard.ErrorText(ctx, \"x\", err, \"\"); e.Unlock() }"},
	{"d", "locker-interface", `func f(ctx context.Context, l sync.Locker, err error) { l.Lock(); guard.ErrorText(ctx, "x", err, ""); l.Unlock() }`},
}

// ctxSlips are the sites whose ctx never ends: a row that does not say
// "unbounded:" is refused.
var ctxSlips = []slip{
	{"a", "nil", `func f(err error) { guard.ErrorText(nil, "x", err, "") }`},
	{"a", "background", `func f(err error) { guard.ErrorText(context.Background(), "x", err, "") }`},
	{"a", "todo", `func f(err error) { guard.ErrorText(context.TODO(), "x", err, "") }`},
	{"a", "inst-background", `func f(err error) { guard.Inspect[int](context.Background(), "x", err, func(error) int { return 0 }) }`},
	{"a", "inspectwith-background", `func f(err error) { guard.InspectWith(context.Background(), "x", err, 1, func(e error, a int) int { return a }) }`},
	{"a", "bg-variable", `func f(err error) { bg := context.Background(); guard.ErrorText(bg, "x", err, "") }`},
	{"a", "var-decl", `func f(err error) { var bg = context.TODO(); guard.ErrorText(bg, "x", err, "") }`},
	{"a", "zero-ctx", `func f(err error) { var c context.Context; guard.ErrorText(c, "x", err, "") }`},
	{"a", "without-cancel", `func f(ctx context.Context, err error) { guard.ErrorText(context.WithoutCancel(ctx), "x", err, "") }`},
	{"a", "without-cancel-var", `func f(ctx context.Context, err error) { run := context.WithoutCancel(ctx); guard.ErrorText(run, "x", err, "") }`},
	{"a", "with-value-bg", `func f(err error) { guard.ErrorText(context.WithValue(context.Background(), 1, 2), "x", err, "") }`},
}

// cleanTwins must produce no finding of any kind.
var cleanTwins = []slip{
	{"", "returns", `func f(err error) { guard.Inspect(context.Background(), "x", err, func(e error) int { n := 0; n++; return n }) }`},
	{"", "local-as", `func f(ctx context.Context, err error) bool { b, _ := guard.Inspect(ctx, "x", err, func(e error) bool { var t *T; return errors.As(e, &t) }); return b }`},
	{"", "param-reuse", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) bool { e = errors.Unwrap(e); return e == nil }) }`},
	{"", "pkg-level-sentinel", "var errX = errors.New(\"x\")\nconst limit = 3\nfunc f(ctx context.Context, err error) bool { b, _ := guard.Inspect(ctx, \"x\", err, func(e error) bool { return errors.Is(e, errX) && len(e.Error()) > limit && errX.Error() != \"\" }); return b }"},
	{"", "pkg-level-func-and-type", "type rd struct{ ok bool }\nfunc helper(e error) bool { return e != nil }\nfunc f(ctx context.Context, err error) rd { r, _ := guard.Inspect(ctx, \"x\", err, func(e error) rd { return rd{helper(e)} }); return r }"},
	{"", "local-type-in-literal", `func f(ctx context.Context, err error) int { type tc struct{ n int }; r, _ := guard.Inspect(ctx, "x", err, func(e error) tc { return tc{len(e.Error())} }); return r.n }`},
	{"", "with-int", `func f(ctx context.Context, err error, limit int) bool { b, _ := guard.InspectWith(ctx, "x", err, limit, func(e error, n int) bool { return len(e.Error()) > n }); return b }`},
	{"", "with-string", `func f(ctx context.Context, err error, name string) bool { b, _ := guard.InspectWith(ctx, "x", err, name, func(e error, n string) bool { return n != "" }); return b }`},
	{"", "with-struct-of-basics", "type opts struct{ n int; s string; a [2]bool }\nfunc f(ctx context.Context, err error, o opts) bool { b, _ := guard.InspectWith(ctx, \"x\", err, o, func(e error, o opts) bool { return o.n > 0 }); return b }"},
	{"", "with-inst", `func f(ctx context.Context, err error) int { v, _ := guard.InspectWith[int, int](ctx, "x", err, 2, func(e error, a int) int { return a }); return v }`},
	{"", "inst-clean", `func f(ctx context.Context, err error) int { v, _ := guard.Inspect[int](ctx, "x", err, func(e error) int { return len(e.Error()) }); return v }`},
	{"", "inside-closure", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) bool { return errors.Is(e, nil) && e.Error() != "" }) }`},
	{"", "other-error", `func f(ctx context.Context, err, other error) { guard.ErrorText(ctx, "x", err, ""); _ = errors.Is(other, nil); _ = other.Error() }`},
	{"", "no-inspect", `func f(err error) { _ = errors.Is(err, nil); mu := &sync.Mutex{}; mu.Lock(); mu.Unlock() }`},
	{"", "before-the-call", `func f(ctx context.Context, err error) { _ = errors.Is(err, nil); _ = err.Error(); guard.ErrorText(ctx, "x", err, "") }`},
	{"", "pass-return", `func f(ctx context.Context, err error) error { _ = guard.ErrorText(ctx, "x", err, ""); return err }`},
	{"", "pass-return-pair", `func f(ctx context.Context, key string, err error) (string, error) { _, _ = guard.ErrorIs(ctx, "x", err, nil); return key, err }`},
	{"", "pass-field", `func f(ctx context.Context, s *S, err error) { _ = guard.ErrorText(ctx, "x", err, ""); s.err = err }`},
	{"", "pass-struct", `func f(ctx context.Context, err error) *S { _ = guard.ErrorText(ctx, "x", err, ""); return &S{err: err} }`},
	{"", "pass-nil-compare", `func f(ctx context.Context, err error) bool { _ = guard.ErrorText(ctx, "x", err, ""); return err != nil }`},
	{"", "pass-chan", `func f(ctx context.Context, err error, ch chan error) { _ = guard.ErrorText(ctx, "x", err, ""); ch <- err }`},
	{"", "assign-to-it", `func f(ctx context.Context, err error, g *Fault2) error { _ = guard.ErrorText(ctx, "x", err, ""); if g != nil { err = g }; return err }`},
	{"", "redeclare-after", `func f(ctx context.Context, err error) error { _ = guard.ErrorText(ctx, "x", err, ""); a, err := two(); _ = a; return err }`},
	{"", "multi-assign-before", `func f(ctx context.Context) error { var err error; _, err = two(); _ = guard.ErrorText(ctx, "x", err, ""); return err }`},
	{"", "switch-nil", `func f(ctx context.Context, err error) int { _ = guard.ErrorText(ctx, "x", err, ""); switch err { case nil: return 1 }; return 0 }`},
	{"", "pass-to-helper", "func f(ctx context.Context, err error) { _ = guard.ErrorText(ctx, \"x\", err, \"\"); keep(err) }\nfunc keep(error) {}"},
	{"", "second-site-same-err", `func f(ctx context.Context, err error) { _ = guard.ErrorText(ctx, "x", err, ""); _, _ = guard.ErrorIs(ctx, "y", err, nil) }`},
	{"", "field-pass", `func f(ctx context.Context, s *S) error { _ = guard.ErrorText(ctx, "x", s.err, ""); return s.err }`},
	{"", "after-unlock", `func f(ctx context.Context, mu *sync.Mutex, err error) { mu.Lock(); x := 1; _ = x; mu.Unlock(); guard.ErrorText(ctx, "x", err, "") }`},
	{"", "before-lock", `func f(ctx context.Context, mu *sync.Mutex, err error) { guard.ErrorText(ctx, "x", err, ""); mu.Lock(); mu.Unlock() }`},
	{"", "other-func", "func f(mu *sync.Mutex) { mu.Lock(); defer mu.Unlock() }\nfunc g(ctx context.Context, err error) { guard.ErrorText(ctx, \"x\", err, \"\") }"},
	{"", "lock-in-closure-not-this", `func f(ctx context.Context, mu *sync.Mutex, err error) { go func() { mu.Lock(); mu.Unlock() }(); guard.ErrorText(ctx, "x", err, "") }`},
	{"", "case-clause-no-lock", `func f(ctx context.Context, c bool, err error) { switch { case c: guard.ErrorText(ctx, "x", err, "") } }`},
	{"", "signal-send-not-a-lock", "type W struct{ wake chan struct{} }\nfunc (w *W) f(ctx context.Context, err error) string { w.wake <- struct{}{}; return guard.ErrorText(ctx, \"x\", err, \"\") }"},
	{"", "locked-named-getter", "type W struct{}\nfunc (*W) lockedCount() {}\nfunc (w *W) f(ctx context.Context, err error) string { w.lockedCount(); return guard.ErrorText(ctx, \"x\", err, \"\") }"},
	{"", "pkg-error-sentinel-read-only", "var gerr error = &T{}\nfunc f(ctx context.Context, err error) string { return guard.ErrorText(ctx, \"x\", err, gerr.Error()) }\nfunc g(ctx context.Context, err error) bool { b, _ := guard.Inspect(ctx, \"x\", err, func(e error) bool { return errors.Is(e, gerr) && gerr.Error() != \"\" }); return b }"},
	{"", "deferred-literal-before-lock", `func f(ctx context.Context, mu *sync.Mutex, err error) { defer func() { guard.ErrorText(ctx, "x", err, "") }(); mu.Lock(); defer mu.Unlock() }`},
	{"", "iife-after-unlock", `func f(ctx context.Context, mu *sync.Mutex, err error) { mu.Lock(); mu.Unlock(); func() { guard.ErrorText(ctx, "x", err, "") }() }`},
	{"", "logger-without-err", `func f(ctx context.Context, err error, l *log.Logger) { guard.ErrorText(ctx, "x", err, ""); l.Printf("%d", 1) }`},
	{"", "std-sentinel-read-only", `func f(ctx context.Context, err error) bool { b, _ := guard.Inspect(ctx, "x", err, func(e error) bool { return errors.Is(e, io.EOF) }); return b }`},
	{"", "trylock-else-released", `func f(ctx context.Context, mu *sync.Mutex, err error) { if mu.TryLock() { mu.Unlock() }; guard.ErrorText(ctx, "x", err, "") }`},
	{"", "trylock-released", `func f(ctx context.Context, mu *sync.Mutex, err error) { if mu.TryLock() { mu.Unlock() }; guard.ErrorText(ctx, "x", err, "") }`},
	{"", "bounded-ctx", `func f(ctx context.Context, err error) { c, cancel := context.WithCancel(ctx); defer cancel(); guard.ErrorText(c, "x", err, "") }`},
}

// outsideTheLints are slips the lints cannot see. Each is documented in the
// package doc ("Outside the lints") with its reason; the test pins that they are
// still not seen, so a lint that learns one must update the doc too.
var outsideTheLints = []slip{
	{"d", "caller-holds", "func g(mu *sync.Mutex, err error) { mu.Lock(); f(err); mu.Unlock() }\nfunc f(err error) { guard.ErrorText(context.Background(), \"x\", err, \"\") }"},
	{"b", "literal-calls-writer", "var g int\nfunc setG() { g = 1 }\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { setG(); return 0 }) }"},
	{"c", "caller-formats", "func f(ctx context.Context, err error) error { _ = guard.ErrorText(ctx, \"x\", err, \"\"); return err }\nfunc g(ctx context.Context, err error) { e := f(ctx, err); println(e.Error()) }"},
	{"c", "alias-local", `func f(ctx context.Context, err error) string { guard.ErrorText(ctx, "x", err, ""); e2 := err; return e2.Error() }`},
	{"c", "alias-through-field", `func f(ctx context.Context, h *S, err error) string { guard.ErrorText(ctx, "x", err, ""); h.err = err; return h.err.Error() }`},
	{"c", "alias-slice", `func f(ctx context.Context, err error) string { guard.ErrorText(ctx, "x", err, ""); es := []error{err}; return es[0].Error() }`},
	{"c", "inspected-field", `func f(ctx context.Context, s *S) string { guard.ErrorText(ctx, "x", s.err, ""); return s.err.Error() }`},
	{"c", "inspected-index", `func f(ctx context.Context, errs []error) string { guard.ErrorText(ctx, "x", errs[0], ""); return errs[0].Error() }`},
	{"c", "helper-formats", "func f(ctx context.Context, err error) { guard.ErrorText(ctx, \"x\", err, \"\"); logIt(err) }\nfunc logIt(e error) { println(e.Error()) }"},
	{"c", "go-statement", `func f(ctx context.Context, err error) { guard.ErrorText(ctx, "x", err, ""); go report(err) }`},
	{"b", "write-through-param", "type B struct{ n int }\nfunc (*B) Error() string { return \"\" }\nfunc f(ctx context.Context, err error) { guard.Inspect(ctx, \"x\", err, func(e error) int { e.(*B).n = 1; return 0 }) }"},
	{"d", "lock-helper", "func f(s *S, err error) { s.lock(); guard.ErrorText(context.Background(), \"x\", err, \"\"); s.unlock() }"},
	{"d", "chan-lock", "func f(sem chan struct{}, err error) { sem <- struct{}{}; guard.ErrorText(context.Background(), \"x\", err, \"\"); <-sem }"},
	{"d", "lock-of-unresolved-type", "func f(w *other.W, err error) { w.Lock(); guard.ErrorText(context.Background(), \"x\", err, \"\"); w.Unlock() }"},
	{"b", "imported-unresolved-read-only", `func f(ctx context.Context, err error) { guard.Inspect(ctx, "x", err, func(e error) int { return len(harnessutil.Cache) }) }`},
	{"d", "once-from-stub", `func f(w *other.W, err error) { w.Once.Do(func() { guard.ErrorText(context.Background(), "x", err, "") }) }`},
}

func TestGuardLintInspectPlanted(t *testing.T) {
	for _, s := range inspectSlips {
		a := plantAnalysis(t, "slip", s.src)
		if n := count(a, s.cat); n == 0 {
			t.Errorf("SLIP (%s) %s: not found; findings %v", s.cat, s.name, a.finds)
		}
	}
	for _, s := range ctxSlips {
		a := plantAnalysis(t, "slip", s.src)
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
		a := plantAnalysis(t, "clean", s.src)
		if len(a.finds) != 0 {
			t.Errorf("clean twin %s: unexpected findings %v", s.name, a.finds)
		}
		// a row that says "unbounded:" is always accepted, whatever the lint infers
		rows := map[string]inspectRow{}
		for _, r := range a.sites {
			k := r.file + ":" + r.fn
			row := rows[k]
			row.n++
			row.ctx, row.onFault, row.why = "unbounded: because the test says so", "fail-closed", "r"
			rows[k] = row
		}
		if got := lintInspectRows(rows, a.sites); len(got) != 0 {
			t.Errorf("clean twin %s: row findings %v", s.name, got)
		}
	}
	for _, s := range outsideTheLints {
		a := plantAnalysis(t, "slip", s.src)
		if n := count(a, s.cat); n != 0 {
			t.Errorf("%s (%s) is documented as outside the lints but the lint now sees it: update the package doc", s.name, s.cat)
		}
	}
}

// TestGuardLintInspectCtxFieldNeedsItsName: a ctx read from a struct field is not
// something the lint can follow; the row names the field.
func TestGuardLintInspectCtxFieldNeedsItsName(t *testing.T) {
	a := plantAnalysis(t, "fld", "func f(d *D, err error) { guard.ErrorText(d.reqCtx, \"x\", err, \"\") }\ntype D struct{ reqCtx context.Context }")
	if len(a.sites) != 1 || a.sites[0].field != "reqCtx" {
		t.Fatalf("%+v", a.sites)
	}
	if got := lintInspectRows(map[string]inspectRow{"fld.go:f": {1, "the request", "fail-closed", "r"}}, a.sites); len(got) != 1 {
		t.Errorf("a row that does not name the field: %v", got)
	}
	if got := lintInspectRows(map[string]inspectRow{"fld.go:f": {1, "unbounded: d.reqCtx is Background, set by newD", "fail-closed", "r"}}, a.sites); len(got) != 0 {
		t.Errorf("a row that names the field: %v", got)
	}
}

// TestGuardLintInspectRows: the (a) table rules on planted rows.
func TestGuardLintInspectRows(t *testing.T) {
	a := plantAnalysis(t, "bad-a", `func f(ctx context.Context, err error) { guard.ErrorText(ctx, "x", err, "") }`)
	key := "bad-a.go:f"
	cases := []struct {
		name string
		rows map[string]inspectRow
		want int
	}{
		{"no-row", nil, 1},
		{"wrong-count", map[string]inspectRow{key: {2, "ctx of the turn", "fail-closed", "r"}}, 1},
		{"stale-row", map[string]inspectRow{"bad-a.go:gone": {1, "ctx", "fixed-text", "r"}, key: {1, "turn", "fail-closed", "r"}}, 1},
		{"unbounded-always-accepted", map[string]inspectRow{key: {1, "unbounded: because", "fail-closed", "r"}}, 0},
		{"ok", map[string]inspectRow{key: {1, "the turn's ctx", "fail-closed", "r"}}, 0},
	}
	for _, c := range cases {
		if got := lintInspectRows(c.rows, a.sites); len(got) != c.want {
			t.Errorf("%s: %d findings, want %d: %v", c.name, len(got), c.want, got)
		}
	}
}

// TestGuardLintInspectTheEightSites is the acceptance set: the replacement of
// each of the eight local copies (fx, toolbash, libfx x2, run_prompt, jsonstr,
// websocket, api_key_func) written as the report's table says, with NO wrapper
// and no restructuring, passes every lint and has a valid row.
func TestGuardLintInspectTheEightSites(t *testing.T) {
	srcs := map[string]string{}
	for _, name := range []string{"sites.go", "stubs.go", "real.go"} {
		raw, err := os.ReadFile(filepath.Join("testdata", "r121sites", name))
		if err != nil {
			t.Fatal(err)
		}
		srcs[name] = string(raw)
	}
	a := analyzeInspect(parseSources(t, srcs))
	for _, f := range a.finds {
		t.Errorf("%s (%s): %s", f.file, f.fn, f.msg)
	}
	if len(a.sites) != 12 {
		t.Errorf("%d call sites, want 12 (8 functions, one with two calls, and the two real-code rewrites)", len(a.sites))
	}
	for _, m := range lintInspectRows(loadInspectRows(t, filepath.Join("testdata", "r121sites", "rows.tsv")), a.sites) {
		t.Error(m)
	}
}
