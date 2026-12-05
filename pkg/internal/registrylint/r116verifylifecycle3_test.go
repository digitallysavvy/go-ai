package registrylint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"testing"
)

// Verifier (round 116, verify-sweep-lifecycle3): mutation shapes for the
// lifecycle lint that were NOT among the ones it was built against. Each case
// is a session-like type written another way; the test lists which ones the
// detector misses (want=true: must be a hit). Known misses are recorded with
// missOK so the report names them and a future fix flips them.
func r116v3Detect(t *testing.T, src string) map[string]bool {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", "package p\n"+src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	pk := r116slLoad(map[string][]*ast.File{"p": {f}}, func(*ast.File) string { return "x.go" }, func(p token.Pos) int { return fset.Position(p).Line })
	out := map[string]bool{}
	for _, h := range r116slDetect(pk) {
		out[h.key] = true
	}
	return out
}

func TestR116VerifyLifecycle3LintShapes(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		key    string
		missOK bool // a known miss: reported, not failed
	}{
		{"baseline: mutex + pending map of chans + Close", `import "sync"
type S struct { mu sync.Mutex; pending map[int]chan int }
func (s *S) Close() {}`, "p.S", false},
		{"embedded session promoted: outer holds the session by embedding", `import "sync"
type base struct { mu sync.Mutex; waiters map[int]chan int }
func (b *base) Close() {}
type Outer struct { base; name string }`, "p.Outer", false},
		{"state machine in a field of another package's type", `import "net/http"
type S struct { srv *http.Server; running bool }
func (s *S) Start() { s.running = true; go func(){ s.srv.ListenAndServe(); s.running = false }() }`, "p.S", false},
		{"goroutine started through a helper two calls deep (free function)", `import "sync"
type S struct { mu sync.Mutex; err error }
func (s *S) Start() { launch(s) }
func launch(s *S) { loop(s) }
func loop(s *S) { go func(){ s.mu.Lock(); s.err = nil; s.mu.Unlock() }() }`, "p.S", false},
		{"goroutine started through a method helper two calls deep", `import "sync"
type S struct { mu sync.Mutex; err error }
func (s *S) Start() { s.a() }
func (s *S) a() { s.b() }
func (s *S) b() { go s.run() }
func (s *S) run() { s.mu.Lock(); s.err = nil; s.mu.Unlock() }`, "p.S", false},
		{"goroutine writes the field only through a setter method", `import "sync"
type S struct { mu sync.Mutex; err error }
func (s *S) Start() { go s.run() }
func (s *S) run() { s.set(nil) }
func (s *S) set(e error) { s.mu.Lock(); s.err = e; s.mu.Unlock() }`, "p.S", false},
		{"named type derived from a struct type", `import "sync"
type base struct { mu sync.Mutex; pending map[int]chan int }
type S base
func (s *S) Close() {}`, "p.S", false},
		{"alias of a session struct", `import "sync"
type base struct { mu sync.Mutex; pending map[int]chan int }
type S = base`, "p.base", false},
		{"lock-free: done channel closed by Close only (no mutex)", `type S struct { done chan struct{} }
func (s *S) Close() { close(s.done) }`, "p.S", false},
		{"generic session", `import "sync"
type S[T any] struct { mu sync.Mutex; pending map[int]chan T }
func (s *S[T]) Close() {}`, "p.S", false},
		{"state held in a plain slice of structs holding funcs, no exit method named like the list", `import "sync"
type w struct{ fn func() }
type S struct { mu sync.Mutex; ws []w }
func (s *S) Shutdownish() {}`, "p.S", false},
		{"session with a sync.Cond and a bool set by a method named Finish", `import "sync"
type S struct { mu sync.Mutex; c *sync.Cond; fin bool }
func (s *S) Finish() { s.mu.Lock(); s.fin = true; s.c.Broadcast(); s.mu.Unlock() }`, "p.S", false},
		{"semaphore channel field + no exit method", `type S struct { sem chan struct{}; n int }
func (s *S) Acquire() { s.sem <- struct{}{} }
func (s *S) Release() { <-s.sem }`, "p.S", false},
		{"type declared inside a func", `import "sync"
func mk() { type S struct { mu sync.Mutex; pending map[int]chan int }; _ = S{} }`, "p.S", false},
		{"anonymous struct var", `import "sync"
var g struct { mu sync.Mutex; pending map[int]chan int }`, "p.g", false},
	}
	var missed []string
	for _, c := range cases {
		got := r116v3Detect(t, c.src)
		hit := got[c.key]
		t.Logf("%-90s hit=%v", c.name, hit)
		if hit {
			continue
		}
		if c.missOK {
			missed = append(missed, c.name)
			continue
		}
		t.Errorf("lint misses a shape it should catch: %s (hits %v)", c.name, keys(got))
	}
	sort.Strings(missed)
	t.Logf("KNOWN MISSES (%d): %s", len(missed), strings.Join(missed, " | "))
}

func keys(m map[string]bool) []string {
	var o []string
	for k := range m {
		o = append(o, k)
	}
	sort.Strings(o)
	return o
}
