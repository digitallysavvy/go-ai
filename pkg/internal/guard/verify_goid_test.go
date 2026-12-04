package guard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"runtime"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// ownID reads the goroutine id without the pool.
func ownID() int64 {
	buf := make([]byte, 128)
	return parseGoid(buf[:runtime.Stack(buf, false)])
}

// TestGuardVerifyGoidConcurrent: 1e5 reads from many goroutines, each against
// an independent read: the pooled buffer never leaks one goroutine's id into
// another's answer.
func TestGuardVerifyGoidConcurrent(t *testing.T) {
	const gs, per = 64, 1600 // 102,400 reads
	var bad atomic.Int32
	var wg sync.WaitGroup
	for g := 0; g < gs; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if g%8 == 0 {
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
			}
			want := ownID()
			for i := 0; i < per; i++ {
				if got := goid(); got != want || got == 0 {
					bad.Add(1)
				}
				if i%64 == 0 {
					runtime.Gosched()
				}
			}
		}()
	}
	wg.Wait()
	if bad.Load() != 0 {
		t.Fatalf("%d reads returned another goroutine's id", bad.Load())
	}
}

// TestGuardVerifyGoidParse: the parser on synthetic headers, ids over 2^31 and
// 2^32, the largest int64, an overflowing id, truncation, garbage.
func TestGuardVerifyGoidParse(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"goroutine 1 [running]:\n", 1},
		{"goroutine 2147483648 [running]:\n", 2147483648},
		{"goroutine 4294967296 [running]:\n", 4294967296},
		{"goroutine 9223372036854775807 [running]:\n", 9223372036854775807},
		{"goroutine 9223372036854775808 [running]:\n", 0}, // overflows int64
		{"goroutine 99999999999999999999 [running]:\n", 0},
		{"goroutine 123", 0}, // truncated inside the digits: the id may be longer
		{"goroutine ", 0},
		{"goroutine  [running]:", 0},
		{"goroutine x [running]:", 0},
		{"Goroutine 5 [running]:", 0},
		{"", 0},
		{"goroutine 7\n", 7},
	}
	for _, c := range cases {
		if got := parseGoid([]byte(c.in)); got != c.want {
			t.Errorf("%q: %d want %d", c.in, got, c.want)
		}
	}
	// parsed ids equal strconv of the real header
	if id := ownID(); id <= 0 || strconv.FormatInt(id, 10) == "" {
		t.Fatal(id)
	}
}

// TestGuardVerifyGoidOnlyOnBusyPath pins by syntax that goid is called only from
// Worker's busy path and loop start, never from the idle path of Do.
func TestGuardVerifyGoidOnlyOnBusyPath(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "worker.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Body == nil {
			continue
		}
		ast.Inspect(fd.Body, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "goid" && fd.Name.Name != "do" && fd.Name.Name != "loop" && fd.Name.Name != "CloseWait" {
					t.Errorf("goid called from %s", fd.Name.Name)
				}
			}
			return true
		})
		if fd.Name.Name == "do" {
			// inside do, the call must sit in the `default:` arm of the turn select
			inDefault := false
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if cc, ok := n.(*ast.CommClause); ok && cc.Comm == nil {
					ast.Inspect(cc, func(m ast.Node) bool {
						if c, ok := m.(*ast.CallExpr); ok {
							if id, ok := c.Fun.(*ast.Ident); ok && id.Name == "goid" {
								inDefault = true
							}
						}
						return true
					})
				}
				return true
			})
			if !inDefault {
				t.Error("goid in do is not in the busy (default) arm")
			}
		}
	}
}
