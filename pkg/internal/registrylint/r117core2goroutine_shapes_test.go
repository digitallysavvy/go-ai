package registrylint

// Round 117 core2: the goroutine detector must see every way a goroutine can
// be started, and must not take a recover that recovers nothing for a guard.

import (
	"go/parser"
	"go/token"
	"testing"
)

func TestR117core2GoroutineDetectorShapes(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want int
	}{
		{"plain literal", `func f(){ go func(){ x() }() }`, 1},
		{"literal with deferred recover", `func f(){ go func(){ defer func(){ _ = recover() }(); x() }() }`, 0},
		{"recover not deferred", `func f(){ go func(){ _ = recover(); x() }() }`, 1},
		{"recover in a nested literal only", `func f(){ go func(){ g := func(){ _ = recover() }; g(); x() }() }`, 1},
		{"deferred literal whose nested literal recovers", `func f(){ go func(){ defer func(){ h := func(){ _ = recover() }; h() }(); x() }() }`, 1},
		{"method value", `func f(s *S){ go s.run() }`, 1},
		{"func value started", `func f(){ fn := func(){ x() }; go fn() }`, 1},
		{"generic function", `func f(){ go run[int](1) }`, 1},
		{"named function", `func f(){ go run() }`, 1},
		{"wait group Go", `func f(){ var wg sync.WaitGroup; wg.Go(func(){ x() }) }`, 1},
		{"errgroup Go", `func f(g *errgroup.Group){ g.Go(func() error { x(); return nil }) }`, 1},
		{"time.AfterFunc", `func f(){ time.AfterFunc(d, func(){ x() }) }`, 1},
		{"context.AfterFunc", `func f(ctx context.Context){ context.AfterFunc(ctx, func(){ x() }) }`, 1},
		{"AfterFunc guarded", `func f(){ time.AfterFunc(d, func(){ defer func(){ _ = recover() }(); x() }) }`, 0},
		{"nested in a closure", `func f(){ h := func(){ go x() }; h() }`, 1},
		{"package-level var", `var v = func(){ go x() }`, 1},
		{"method named Go with two args", `func f(){ a.Go(1, 2) }`, 0},
	}
	for _, c := range cases {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "x.go", "package p\n"+c.src, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := len(r117cgFileHits(f, "x.go")); got != c.want {
			t.Errorf("%s: %d hits, want %d", c.name, got, c.want)
		}
	}
}
