package registrylint

// Mutation test of the lifecycle detector (round 116, sweep-lifecycle3): every
// session shape the verifier found missing, as the bare skeleton the verifier
// used and as a realistic type, must be caught; plain state-free types must not.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strings"
	"testing"
)

func r116sl3Detect(t *testing.T, src string) map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", "package x\n"+src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, src)
	}
	pkgs := r116slLoad(map[string][]*ast.File{"x": {f}}, func(*ast.File) string { return "x.go" }, func(p token.Pos) int { return fset.Position(p).Line })
	out := map[string]string{}
	for _, h := range r116slDetect(pkgs) {
		out[strings.TrimPrefix(h.key, "x.")] = r116slNames(h.state) + "/" + strings.Join(h.why, "")
	}
	return out
}

func TestR116SweepLifecycle3DetectorShapes(t *testing.T) {
	const pre = "import (\n\"context\"\n\"sync\"\n\"sync/atomic\"\n)\nvar _ = context.Background\nvar _ sync.Mutex\nvar _ atomic.Bool\n"
	// The 8 shapes of the verifier's CR-1, skeleton form (no method at all).
	skeletons := map[string]string{
		"zzC": "type zzC struct{ closed atomic.Bool; ch chan int }",
		"zzD": "type zzD struct{ mu sync.RWMutex; waiters map[int]chan int }",
		"zzG": "type zzG struct{ mu sync.Mutex; inflight map[int]func() }",
		"zzQ": "type zzQ struct{ mu sync.Mutex; quit chan struct{} }",
		"zzS": "type zzS struct{ mu sync.Mutex; stopping bool }",
		"zzW": "type zzW struct{ ctx context.Context; cancel context.CancelFunc; wg sync.WaitGroup }",
		"zzK": "type zzK struct{ mu sync.Mutex; shutdown bool; cond *sync.Cond }",
		"zzT": "type zzT struct{ sync.Mutex; terminated bool }",
	}
	// The same shapes under names the word list does not know, found by shape only.
	shapes := map[string]string{
		// B1: slice of structs holding a channel, no state word anywhere
		"b1": "type item struct{ reply chan int }\ntype b1 struct{ mu sync.Mutex; q []*item }",
		// B1: map of funcs
		"b1f": "type b1f struct{ mu sync.Mutex; hooks map[string]func() }",
		// B2: a func field a method nils
		"b2n": "type b2n struct{ mu sync.Mutex; hook func() }\nfunc (b *b2n) Fire() { b.hook = nil }",
		// B2: a chan field a method closes, under a named chan type
		"b2c": "type sig chan struct{}\ntype b2c struct{ mu sync.Mutex; s sig }\nfunc (b *b2c) Fire() { close(b.s) }",
		// B3: every exit method name
		"b3a": "type b3a struct{ mu sync.Mutex; n int }\nfunc (b *b3a) Close() error { return nil }",
		"b3b": "type b3b struct{ wg sync.WaitGroup }\nfunc (b *b3b) Wait() {}",
		"b3c": "type b3c struct{ n atomic.Int32 }\nfunc (b *b3c) Destroy() {}",
		"b3d": "type b3d struct{ mu sync.Mutex }\nfunc (b *b3d) Shutdown() {}",
		"b3e": "type b3e struct{ mu sync.Mutex }\nfunc (b *b3e) Abort() {}",
		"b3f": "type b3f struct{ c chan int }\nfunc (b *b3f) Done() <-chan int { return b.c }",
		"b3g": "type b3g struct{ mu sync.Mutex }\nfunc (b *b3g) Stop() {}",
		"b3h": "type b3h struct{ cancel context.CancelFunc }\nfunc (b *b3h) Cancel() {}",
		// B3 through a generic receiver
		"b3gen": "type b3gen[T any] struct{ mu sync.Mutex }\nfunc (b *b3gen[T]) Close() {}",
		// B4: a flag a method sets
		"b4":  "type b4 struct{ mu sync.Mutex; off bool }\nfunc (b *b4) Go() { b.off = true }",
		"b4a": "type b4a struct{ off atomic.Bool }\nfunc (b *b4a) Go() { b.off.Store(true) }",
		// C: a goroutine started in a method writes a field; no lock at all
		"cgo": "type cgo struct{ n int }\nfunc (c *cgo) Run() { go func() { c.n++ }() }",
		"cgm": "type cgm struct{ err error }\nfunc (c *cgm) Run() { go c.loop() }\nfunc (c *cgm) loop() { c.err = nil }",
		// embedded mutex with a close in a method
		"emb": "type emb struct{ sync.Mutex; done chan int }\nfunc (e *emb) Fin() { close(e.done) }",
	}
	negatives := map[string]string{
		"plain":    "type plain struct{ mu sync.Mutex; name string; n int }",
		"cfg":      "type cfg struct{ A string; B int; F func() }",
		"strmap":   "type strmap struct{ mu sync.Mutex; m map[string]string; l []string }",
		"gonowrit": "type gonowrit struct{ n int }\nfunc (c *gonowrit) Run() { go func() { println(c.n) }() }",
		"nolock":   "type nolock struct{ n int }\nfunc (c *nolock) Close() {}",
		"once":     "type once struct{ o sync.Once; n int }",
	}
	for name, src := range skeletons {
		if _, ok := r116sl3Detect(t, pre+src)[name]; !ok {
			t.Errorf("skeleton %s not detected:\n%s", name, src)
		}
	}
	for name, src := range shapes {
		if _, ok := r116sl3Detect(t, pre+src)[name]; !ok {
			t.Errorf("shape %s not detected:\n%s", name, src)
		}
	}
	for name, src := range negatives {
		if got, ok := r116sl3Detect(t, pre+src)[name]; ok {
			t.Errorf("negative %s detected (%s):\n%s", name, got, src)
		}
	}
	// The 8 CR-1 shapes must also be caught when written with the method that
	// makes them a session (the realistic form).
	real := map[string]string{
		"zzQ": "type zzQ struct{ mu sync.Mutex; quit chan struct{} }\nfunc (z *zzQ) Close() { close(z.quit) }",
		"zzS": "type zzS struct{ mu sync.Mutex; stopping bool }\nfunc (z *zzS) Stop() { z.mu.Lock(); z.stopping = true; z.mu.Unlock() }",
		"zzW": "type zzW struct{ ctx context.Context; cancel context.CancelFunc; wg sync.WaitGroup }\nfunc (z *zzW) Close() { z.cancel(); z.wg.Wait() }",
		"zzK": "type zzK struct{ mu sync.Mutex; shutdown bool; cond *sync.Cond }\nfunc (z *zzK) Close() { z.mu.Lock(); z.shutdown = true; z.cond.Broadcast(); z.mu.Unlock() }",
		"zzT": "type zzT struct{ sync.Mutex; terminated bool }\nfunc (z *zzT) Terminate() { z.terminated = true }",
	}
	for name, src := range real {
		if _, ok := r116sl3Detect(t, pre+src)[name]; !ok {
			t.Errorf("realistic %s not detected:\n%s", name, src)
		}
	}
	// the sig is deterministic and names the field that made the type a hit
	got := r116sl3Detect(t, pre+skeletons["zzD"])["zzD"]
	if !strings.HasPrefix(got, "waiters") {
		t.Errorf("zzD sig %q does not name waiters", got)
	}
	var keys []string
	for k := range shapes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
}
