// Package faultcell runs generated fault cells for the caller sweep (round
// 118). A cell plugs a faulting piece of caller code (a panic of some value, a
// runtime.Goexit, a block past cancellation) into one place the SDK runs it
// on a goroutine of its own, and asserts the fault became the call's error,
// the error callback and the stream error, exactly once, with no hang and no
// leaked goroutine.
//
// A fault that is not routed ends the process, so every cell runs in a child
// process: the parent re-executes the test binary for one cell, and a crash
// (exit status 2), a hang (the child's own timeout) or a failed assertion is
// reported as that cell's failure instead of killing the test binary.
//
// It is test support only (it imports testing); nothing in the SDK imports it.
package faultcell

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
)

// Env names the cell a child process runs.
const Env = "R118_FAULTCELL"

// ChildTimeout bounds one child (a hang is a failed cell, not a hung suite).
const ChildTimeout = 90 * time.Second

// Cell is one generated cell. Run is called in the child process only; it
// fails the test (t.Fatalf) when the fault was not routed. The goroutine leak
// check is part of the cell: a goroutine the cell started and that still runs
// SDK code when Run returns fails it.
type Cell struct {
	Name string
	Run  func(t *testing.T)
}

// RunAll runs every cell, each in its own child process, up to four at once.
// It must be called from a top-level test (the child selects the test by
// name). In the child it runs only the cell the environment names.
func RunAll(t *testing.T, cells []Cell) {
	t.Helper()
	if strings.Contains(t.Name(), "/") {
		t.Fatalf("faultcell.RunAll must be called from a top-level test, not %s", t.Name())
	}
	if name := os.Getenv(Env); name != "" {
		for _, c := range cells {
			if c.Name == name {
				snap := gosnap.Take()
				c.Run(t)
				snap.Settled(t)
				fmt.Printf("FAULTCELL-RAN %s\n", name)
				return
			}
		}
		t.Fatalf("no cell %q in %s", name, t.Name())
		return
	}
	seen := map[string]bool{}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, c := range cells {
		if seen[c.Name] {
			t.Fatalf("duplicate cell name %q", c.Name)
		}
		seen[c.Name] = true
	}
	for _, c := range cells {
		c := c
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			msg := runChild(t.Name(), c.Name)
			if msg != "" {
				t.Errorf("cell %s: %s", c.Name, msg)
			}
		}()
	}
	wg.Wait()
	t.Logf("%d cells, each in a child process", len(cells))
}

func runChild(test, cell string) string {
	exe, err := os.Executable()
	if err != nil {
		return "cannot find the test binary: " + err.Error()
	}
	cmd := exec.Command(exe, "-test.run=^"+regexp.QuoteMeta(test)+"$", "-test.count=1", "-test.timeout="+ChildTimeout.String())
	cmd.Env = append(os.Environ(), Env+"="+cell)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	runErr := cmd.Run()
	text := out.String()
	if runErr != nil {
		kind := "failed"
		switch {
		case strings.Contains(text, "panic: test timed out"):
			kind = "HANG (child timed out)"
		case strings.Contains(text, "\npanic:") || strings.HasPrefix(text, "panic:") || strings.Contains(text, "fatal error:"):
			kind = "the process was killed by an unrouted fault"
		}
		return kind + ": " + tail(text, 1800)
	}
	if !strings.Contains(text, "FAULTCELL-RAN "+cell) {
		return "the child did not run the cell: " + tail(text, 600)
	}
	return ""
}

func tail(s string, n int) string {
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

// Fault is one kind of fault of caller code.
type Fault struct {
	Name string
	Fire func()
}

type badValue struct{}

func (badValue) Error() string  { panic("faultcell: Error of the panic value panics") }
func (badValue) String() string { panic("faultcell: String of the panic value panics") }

// Faults is the fault kinds every cell crosses with its site: a panic with an
// error value, a panic(nil), a panic with a value whose own Error / String
// panics, and runtime.Goexit (what t.Fatal does).
var Faults = []Fault{
	{"panic-error", func() { panic(fmt.Errorf("faultcell: boom")) }},
	{"panic-nil", func() { panic(nil) }},
	{"panic-badvalue", func() { panic(badValue{}) }},
	{"goexit", func() { runtime.Goexit() }},
}

// IsFaultText reports whether s is the text of a routed fault.
func IsFaultText(s string) bool {
	return strings.Contains(s, "panicked") || strings.Contains(s, "runtime.Goexit") || strings.Contains(s, "ended its goroutine") || strings.Contains(s, "faultcell")
}

// Within fails the test when fn does not return (a hang).
func Within(t *testing.T, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatalf("HANG: %s did not return", what)
	}
}

// NoBareGo fails the test when a non-test file of dir holds more `go`
// statements than want. The goroutines of the WebSocket streams start through
// Session.Go (guard.Go), so a stream package wants 0; a package
// that keeps a bare `go` (a pipe writer of SDK data) names the count here, so a
// new one is a deliberate edit.
func NoBareGo(t *testing.T, dir string, want int) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	got := 0
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, dir+"/"+n, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(x ast.Node) bool {
			if _, ok := x.(*ast.GoStmt); ok {
				got++
			}
			return true
		})
	}
	if got != want {
		t.Fatalf("%s has %d bare go statements, want %d: start goroutines with Session.Go / guard.Go (round 118, 120)", dir, got, want)
	}
}

// NoTerminalDefer fails the test when a non-test file of dir defers a call of
// CloseParts: a WebSocket stream's run goroutine is started with Session.Go,
// whose guard closes the parts after the run's fault is recorded (round 120);
// a deferred close in the run body would publish the end of the stream before
// the guard has seen a fault of the body (rounds 118 / 119: the consumer read a
// clean io.EOF for a run that faulted).
func NoTerminalDefer(t *testing.T, dir string) {
	t.Helper()
	found, err := terminalDefers(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range found {
		t.Errorf("%s defers CloseParts: the session guard closes the parts after the run's fault is recorded", f)
	}
}

// terminalDefers lists "file:line" of every deferred CloseParts call in the
// non-test files of dir.
func terminalDefers(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	var out []string
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, dir+"/"+n, nil, 0)
		if err != nil {
			return nil, err
		}
		ast.Inspect(f, func(x ast.Node) bool {
			if d, ok := x.(*ast.DeferStmt); ok {
				if se, ok := d.Call.Fun.(*ast.SelectorExpr); ok && se.Sel.Name == "CloseParts" {
					out = append(out, fmt.Sprintf("%s/%s:%d", dir, n, fset.Position(d.Pos()).Line))
				}
			}
			return true
		})
	}
	return out, nil
}
